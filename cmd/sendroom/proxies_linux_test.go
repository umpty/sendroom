package main_test

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	proxied    = "localhost:8443"
	proxiedURL = "https://" + proxied
	inReadme   = "127.0.0.1:8080"
)

// block returns the first block of code after some words in the README.
func block(t *testing.T, after string) string {
	t.Helper()

	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	check(t, err)

	_, rest, found := strings.Cut(string(readme), after)
	if !found {
		t.Fatalf("%q is not in the README", after)
	}

	return regexp.MustCompile("(?s)```[a-z]*\n(.*?)```").FindStringSubmatch(rest)[1]
}

// line returns a setting that the README names between other words.
func line(t *testing.T, setting string) string {
	t.Helper()

	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	check(t, err)

	return regexp.MustCompile("`(" + setting + " [^`]+)`").FindStringSubmatch(string(readme))[1]
}

// certificate makes one for this machine that signs itself.
func certificate(t *testing.T, directory string) (certificate, secret string) {
	t.Helper()

	private, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	check(t, err)

	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), DNSNames: []string{"localhost"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true,
	}
	signed, err := x509.CreateCertificate(rand.Reader, template, template, private.Public(), private)
	check(t, err)

	encoded, err := x509.MarshalPKCS8PrivateKey(private)
	check(t, err)

	certificate, secret = filepath.Join(directory, "certificate.pem"), filepath.Join(directory, "secret.pem")
	check(t, os.WriteFile(certificate, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: signed}), 0o600))
	check(t, os.WriteFile(secret, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: encoded}), 0o600))

	return certificate, secret
}

// caddy starts Caddy as the README says, and returns the certificate to trust.
func caddy(t *testing.T, room *world) string {
	t.Helper()

	file := filepath.Join(t.TempDir(), "Caddyfile")
	content := strings.NewReplacer("files.example.com", proxied, inReadme, strings.TrimPrefix(room.address, "http://"),
		"{\n\tservers", "{\n\thttp_port 8081\n\tservers").Replace(block(t, "A complete `Caddyfile`"))
	check(t, os.WriteFile(file, []byte(content), 0o600))

	data := t.TempDir()
	start(t, []string{"XDG_DATA_HOME=" + data, "XDG_CONFIG_HOME=" + data}, "caddy", "run", "--config", file, "--adapter", "caddyfile")

	return filepath.Join(data, "caddy", "pki", "authorities", "local", "root.crt")
}

// nginx starts nginx with the lines of the README, in the settings that it is installed with.
func nginx(t *testing.T, room *world) string {
	t.Helper()

	directory := t.TempDir()
	certificate, secret := certificate(t, directory)

	installed, err := os.ReadFile("/etc/nginx/nginx.conf")
	check(t, err)

	lines := strings.ReplaceAll(block(t, "For nginx, "), inReadme, strings.TrimPrefix(room.address, "http://"))
	lines = strings.ReplaceAll(lines, "$host;", "$host:$server_port;")
	server := "server {\nlisten 8443 ssl;\nserver_name localhost;\nssl_certificate " + certificate + ";\nssl_certificate_key " + secret + ";\n" + lines + "}\n"
	content := strings.Replace(string(installed), "include /etc/nginx/conf.d/*.conf;", server, 1)
	content = regexp.MustCompile(`(?m)^(user|pid|error_log) .*$|access_log .*;`).ReplaceAllString(content, "")

	content = regexp.MustCompile(`worker_connections +\d+;`).ReplaceAllString(content, line(t, "worker_connections"))

	file := filepath.Join(directory, "nginx.conf")
	check(t, os.WriteFile(file, []byte(line(t, "worker_rlimit_nofile")+"\npid "+filepath.Join(directory, "pid")+";\n"+content), 0o600)) //nolint:gosec // the test made the directory
	start(t, nil, "nginx", "-c", file, "-e", "stderr", "-g", "daemon off;")

	return certificate
}

func start(t *testing.T, environment []string, name string, arguments ...string) {
	t.Helper()

	log, err := os.Create(filepath.Join(t.TempDir(), "log"))
	check(t, err)

	command := exec.CommandContext(context.WithoutCancel(t.Context()), name, arguments...)
	command.Env = append(os.Environ(), environment...)
	command.Stdout, command.Stderr = log, log
	check(t, command.Start())

	t.Cleanup(func() {
		// nginx has its memory in other processes.
		t.Logf("memory of %s: %d MB", name, peak(t, command.Process.Pid))
		check(t, interrupt(command.Process))

		if err := command.Wait(); err != nil {
			t.Logf("%s: %v", name, err)
		}

		said, err := os.ReadFile(log.Name())
		check(t, err)

		if t.Failed() {
			t.Logf("%s said\n%s", name, said[max(0, len(said)-4000):])
		}

		check(t, log.Close())
	})
}

// secureDialer opens connections to a proxy with TLS.
func secureDialer(t *testing.T, address string, trust *tls.Config) func() (net.Conn, error) {
	t.Helper()

	return func() (net.Conn, error) {
		conn, err := (&tls.Dialer{NetDialer: &net.Dialer{Timeout: patience}, Config: trust}).DialContext(t.Context(), "tcp", address)
		if err != nil {
			return nil, fmt.Errorf("dial: %w", err)
		}

		return conn, nil
	}
}

// TestStrangersDoNotStopTheOthersBehindAProxy needs Caddy and nginx. scripts/proxies.sh runs it where they are.
func TestStrangersDoNotStopTheOthersBehindAProxy(t *testing.T) { //nolint:paralleltest // the proxies have one port
	if os.Getenv("SENDROOM_PROXIES") == "" {
		t.Skip("SENDROOM_PROXIES is not set")
	}

	//nolint:paralleltest // see above
	for name, proxy := range map[string]struct {
		start     func(*testing.T, *world) string
		perSecond float64
	}{"caddy": {caddy, 500}, "nginx": {nginx, 1500}} {
		for _, test := range append([]storm{{}}, storms()...) {
			t.Run(name+" "+test.name, func(t *testing.T) {
				room := newWorld(t)
				secret := room.must("", key, "add", "me")
				root := proxy.start(t, room)
				trust := &tls.Config{RootCAs: x509.NewCertPool(), MinVersion: tls.VersionTLS12}
				client := &http.Client{Timeout: patience, Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: trust}}

				room.address, room.more = proxiedURL, []string{"SSL_CERT_FILE=" + root}

				wait(t, name, func() bool {
					content, err := os.ReadFile(root) //nolint:gosec // the test chose the path
					if err != nil || !trust.RootCAs.AppendCertsFromPEM(content) {
						return false
					}

					conn, err := secureDialer(t, proxied, trust)()

					return err == nil && conn.Close() == nil
				})

				if test.name != "" {
					stop := test.rage(t, proxy.perSecond, secureDialer(t, proxied, trust))
					defer func() { t.Logf("%d unfinished ones in a second", stop()) }()

					time.Sleep(12 * time.Second)
				}

				room.must(secret, login, room.address)

				if test.name == "" {
					crawl(t, room, 30*megabyte, megabyte)
					crawl(t, room, 1500<<10, 30<<10)
				}

				ordinary(t, room, client, strings.TrimSpace(secret))
			})
		}
	}
}

// crawl sends over a line that takes longer than a proxy waits for one large request.
func crawl(t *testing.T, room *world, size, perSecond int) {
	t.Helper()

	const (
		ticks      = 20
		lineBuffer = 32 << 10
	)

	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	check(t, err)

	var work sync.WaitGroup

	work.Go(func() {
		for {
			outside, over := listener.Accept()
			if over != nil {
				return
			}

			// The system would keep megabytes on the way otherwise.
			if line, ok := outside.(*net.TCPConn); !ok || line.SetReadBuffer(lineBuffer) != nil {
				t.Error("the line has a buffer")
			}

			inside, problem := (&net.Dialer{}).DialContext(t.Context(), "tcp", proxied)
			if problem != nil {
				t.Error(problem)

				return
			}

			work.Go(func() {
				defer inside.Close() //nolint:errcheck // the other side may have closed it

				for {
					if _, over := io.CopyN(inside, outside, int64(perSecond/ticks)); over != nil {
						return
					}

					time.Sleep(time.Second / ticks)
				}
			})
			work.Go(func() {
				defer outside.Close() //nolint:errcheck // the other side may have closed it

				_, _ = io.Copy(outside, inside) //nolint:errcheck // it ends when either side does
			})
		}
	})

	source := room.file("crawling-"+strconv.Itoa(perSecond), size)
	_, port, err := net.SplitHostPort(listener.Addr().String())
	check(t, err)

	secret := []string{"SENDROOM_SERVER=https://localhost:" + port, "SENDROOM_KEY=" + strings.TrimSpace(room.must("", key, "add", "slow-"+strconv.Itoa(perSecond)))}
	began := time.Now()

	// So long takes a line that is used well, and as much again.
	enough := time.Minute + 2*time.Second*time.Duration(size/perSecond)
	ctx, cancel := context.WithTimeout(t.Context(), enough)

	defer cancel()

	command := room.command(secret, send, source)
	stop := context.AfterFunc(ctx, func() { check(t, command.Process.Kill()) })

	defer stop()

	said, err := command.CombinedOutput()
	t.Logf("%d kB at %d kB a second took %v: %s", size/1000, perSecond/1000, time.Since(began).Round(time.Second), said)

	if err != nil {
		t.Errorf("not sent: %v", err)
	}

	check(t, listener.Close())
	work.Wait()
}
