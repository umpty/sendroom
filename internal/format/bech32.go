package format

import (
	"encoding/base32"
	"strings"
)

const (
	identityPrefix = "age-secret-key-pq-"
	letters        = "qpzry9x8gf2tvdw0s3jn54khce6mua7l"
	checkLength    = 6
	letterBits     = 5
	letterMask     = 1<<letterBits - 1
	topShift       = 25
	lowBits        = 1<<topShift - 1
)

// identityText writes 32 bytes the way age writes a private key, in Bech32 as in BIP 173. The library has no function
// for a key that is not random, and the tests compare this one with it.
func identityText(seed []byte) string {
	body := base32.NewEncoding(letters).WithPadding(base32.NoPadding).EncodeToString(seed)

	values := make([]byte, 0, len(identityPrefix)+len(identityPrefix)+1+len(body)+checkLength)
	for _, letter := range []byte(identityPrefix) {
		values = append(values, letter>>letterBits)
	}

	values = append(values, 0)
	for _, letter := range []byte(identityPrefix) {
		values = append(values, letter&letterMask)
	}

	for _, letter := range []byte(body) {
		values = append(values, byte(strings.IndexByte(letters, letter))) //nolint:gosec // there are 32 letters
	}

	sum := polymod(append(values, make([]byte, checkLength)...)) ^ 1

	var check strings.Builder
	for index := range checkLength {
		check.WriteByte(letters[sum>>(letterBits*(checkLength-1-index))&letterMask])
	}

	return strings.ToUpper(identityPrefix + "1" + body + check.String())
}

func polymod(values []byte) uint32 {
	generator := [letterBits]uint32{0x3b6a57b2, 0x26508e6d, 0x1ea119fa, 0x3d4233dd, 0x2a1462b3}
	sum := uint32(1)

	for _, value := range values {
		top := sum >> topShift
		sum = sum&lowBits<<letterBits ^ uint32(value)

		for index, part := range generator {
			if top>>index&1 == 1 {
				sum ^= part
			}
		}
	}

	return sum
}
