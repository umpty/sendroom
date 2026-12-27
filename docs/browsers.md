# What browsers can do

Sending and saving files of many gigabytes has to work without filling the memory. This was measured on 27 December 2026 by `web/test/large/browser.ts`, which drives browsers as people have them, on workers of GitHub (`browsers.yml`).

| | Chrome 159, Linux | Firefox 162, Linux | Safari 27.2, macOS 26.7 | Safari 26.4, simulated iPhone |
|---|---|---|---|---|
| How it saves | As a stream | As a stream | Over the disk | Over the disk |
| Sending 5 GB | 73 MB/s | 67 MB/s | 137 MB/s | 93 MB/s |
| Saving 5 GB | 134 MB/s | 79 MB/s | 136 MB/s | 57 MB/s |
| Saving an archive of 5 GB | 85 MB/s | 57 MB/s | 37 MB/s | |
| Saving 5 GB over a slow line | 8 minutes | 8 minutes | 10 minutes | |
| Memory for sending, at most | 130 MB | 350 MB | 30 MB | |
| Memory for saving, at most | 60 MB | 120 MB | 230 MB | 160 MB |

- Every file was compared with what was sent, but not on the iPhone: there the page handed the file to the browser, which asks before it keeps it. `unzip` and Python opened the archives.
- Memory is that of all processes of the browser, less what it was before.
- The Macs are other machines, so their speed says nothing about the browser.
- A browser ends a service worker that hears nothing for half a minute. Over the slow line the download went on for eight minutes, because the page keeps the worker awake.
- Safari has the file twice for a while: in the storage of the page, and in the downloads. Without room for that, files over 256 MB are too large for it.
- Safari does not let a driver choose files, so there the page made its file itself, in its own storage.
- A driver that records the traffic, as Playwright does, makes a browser keep all of it in its memory. Numbers from such a test are wrong by the size of the file.

## Not tested

- A phone in the hand. A simulated one has the memory of the computer. Browsers on phones stop pages in the background, also when the screen goes dark, and nothing here can prevent that. The upload goes on when the page is back, as long as the browser did not throw it away.
- Chrome on Android. The simulated phone crashed in its graphics before it could send. Its engine is that of Chrome on Linux.
- Private windows, which give a page less storage.
- Other browsers on an iPhone. All of them are Safari inside, but some of them do not save what a page hands over.
