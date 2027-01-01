# Sending files straight between devices

`extension/rtc/files` sends files from one device to another: phone to phone,
phone to browser, phone to terminal. The devices meet in a room of GoFastr's
`battery/rtc`. The server only introduces them. The files travel over WebRTC
data channels between the devices, encrypted, and the server never sees them.

It is a Go library without a screen, like [`extension/rtc/voice`](rtc.md#voice-calls-without-a-webview):
your app draws `State`. It uses `github.com/pion/webrtc/v4` and needs no C
compiler. It runs inside a phone app bound with gomobile on iOS and Android and
in terminal and desktop programs on macOS, Windows and Linux. Only apps that
import the package carry WebRTC.

```go
import rtcfiles "github.com/DonaldMurillo/gofastr-native/extension/rtc/files"

room, err := rtcfiles.Join(rtcfiles.Config{
	URL:       rtc.BuildSignalWSURL("https://chat.example.com", "/rtc/signal?room=desk"),
	AuthToken: bearerToken,
	Dir:       filepath.Join(dataDir, "received"), // private to the app
	OnChange:  redraw,
})
if err != nil {
	return err // the address, the token or the folder is not usable
}
defer room.Close()

// Send: a picked file, by its handle. Nothing is read before the other side accepts.
ids, err := room.Send(peerID, rtcfiles.FromHandle(picked))

// Receive: offers show up in State and wait for an answer.
for _, transfer := range room.State().Transfers {
	if transfer.Direction == rtcfiles.Receiving && transfer.Status == rtcfiles.Waiting {
		err = room.Accept(transfer.ID) // or room.Decline(transfer.ID)
	}
}
```

## What the app sees

`Join` checks the `Config`, opens the folder and returns at once. The room
connects in the background. `OnChange` runs after each change, from a goroutine
of the room and never twice at once. It may call the room, also `Close`.

`room.State()` is a copy:

| Field | Meaning |
| --- | --- |
| `Phase` | `connecting`, `connected`, `reconnecting` or `ended`: the connection to the room's server. |
| `Err` | Why the room ended, or what keeps it from connecting. |
| `Self` | This device's ID in the room. |
| `Paused` | True between `Pause` and `Resume`. |
| `Peers` | The other devices in join order, each with `ID`, `User`, `Name`, `Link`, `Reason`, `Relayed` and `Away`. |
| `Transfers` | Every transfer in the order it started. |

A peer's `Link` is `opening`, `ready`, `slow` or `blocked`. `Reason` says in
words why a link is slow or blocked and when it runs through the relay. `Away`
is a device that lost the server while a file with it goes on.

A `Transfer` has `ID`, `Direction` (`sending` or `receiving`), `Peer`,
`PeerName`, `Name`, `MediaType`, `Size`, `Done` (bytes so far), `Speed` (bytes
per second), `Status`, `Reason`, `Verified` and, once a received file is
complete, `File`. `Status` is `waiting`, `active`, `done`, `declined`,
`cancelled` or `failed`. `Verified` is true for a received file whose SHA-256
the sender gave and this device checked. It stays false for a sent file: the
other device's `ack` does not say whether it checked the hash.

| Call | What it does |
| --- | --- |
| `Send(peerID, sources...)` | Offers files. Returns one transfer ID per source. |
| `Accept(id)` | Takes an offered file. Returns `ErrDiskFull`, and leaves the offer open, when the file does not fit. |
| `Decline(id)` | Refuses an offered file. |
| `Cancel(id)` | Stops a waiting or running transfer in either direction. The unfinished file is removed. |
| `Dismiss(id)` | Takes a finished transfer out of `State`. A received file stays. |
| `Pause()`, `Resume()`, `NetworkChanged()` | See [phones](#phones). |
| `Close()` | Leaves the room, cancels what runs and removes unfinished files. Received files stay. |

A `Source` is a name, a media type, a size and a function that opens a reader.
`FromHandle` makes one from a `device/files` handle, so a picked file on a phone
needs no path. `FromPath` makes one from a path on a computer. The reader's
`Close` must unblock a pending `Read`.

A received file is a `*Received`: `Open()` reads it, `Export()` describes it for
`files.StreamExport`, `Handle()` opens it as a `device/files` handle for the
sharing service or for sending it on, `Path()` is its place on disk for programs
on a computer, and `Remove()` deletes it.

## The format on the wire

Browsers and other programs speak the same format, so it is fixed:

- **Room messages** are those of `battery/rtc`: `snapshot` with `self`, `peers`
  and `iceServers`, `join`, `leave`, `signal` with `offer`, `answer` and `ice`,
  and `iceServers`. Of two peers the one that sorts first makes the offer and
  the other, the polite one, waits for it. The order is the join order, then
  the ID.
- **One data channel per pair of peers**, created by both sides before the
  offer (pre-negotiated), reliable and ordered. Label and ID are `Config.Label`
  and `Config.ChannelID`, by default `"files"` and `0`.
- **Text frames** are JSON:
  `{"t":"offer","id","name","size","mime"}`, `{"t":"accept","id"}`,
  `{"t":"decline","id"}`, `{"t":"cancel","id"}`, `{"t":"done","id","sha256"}`
  and `{"t":"ack","id","ok":bool}`. `sha256` is empty when the sender computed
  none. IDs match `[A-Za-z0-9_-]{1,64}`. Nothing is sent before `accept`.
- **Binary frames** carry at most 64 KiB of file data after a 4-byte big-endian
  key: the 32-bit FNV-1a hash of the transfer ID. The sender picks IDs whose
  keys differ among its running transfers to that peer.
- `done` follows the last chunk. The receiver answers `ack` after checking the
  size and, when given, the hash. An offer over the receiver's size limit gets
  `decline`. More bytes than offered get `cancel`.

The format has no way to continue a broken file. A transfer that failed is sent
again from the start.

## Memory, disk and names

- A file is read and written in 64 KiB pieces. The sender stops reading while
  2 MiB wait in the channel and goes on below 512 KiB, so a slow receiver costs
  no memory. Up to eight files per peer are read at once, each with its own
  reader, so one slow source holds no other back.
- The SHA-256 is computed on both sides while the bytes stream.
- A received file is written to `Config.Dir` under a temporary name
  (`.part-…`) and gets its name only when it is complete and checked. A broken
  or cancelled file leaves nothing.
- Names from other devices are made safe before they are shown or stored: no
  folders, no control or direction-changing characters, no names Windows keeps
  for devices (`CON`, `NUL`, `COM1` …), no leading dot, at most 120 bytes. Two
  files with one name both stay: the second becomes `name (2).ext`.
- Every path goes through an `os.Root`, so no name and no symbolic link in the
  folder leads out of it. A name that is taken, also by a link, is not replaced
  or followed, also on storage without hard links.
- `Accept` returns `ErrDiskFull` before anything is sent when the file, the
  files already accepted and a 16 MiB reserve do not fit on the disk.
- A running room holds a lock file in the folder. `Join` removes the unfinished
  files of rooms whose process is gone and leaves those of running ones alone.
  This needs file locks, which Linux, Android, macOS, iOS and Windows have.
- Zero-byte files and files up to `Config.MaxFileBytes` (4 GiB by default) go
  through the same way.

## Limits against floods

Every message from another device is treated as hostile.

| Limit | Value |
| --- | --- |
| Peers a room connects to | 16 (`MaxPeers`) |
| Unanswered offers `Send` keeps open per peer | 16 (`MaxOpenOffers`). Further files wait. |
| Unanswered offers from one peer | 64 (`MaxIncomingOffers`). Further ones are declined, which is no fault. |
| Received transfers of one peer in `State` | 128 (`MaxPeerTransfers`), finished ones included. |
| Transfers in `State` | 256 (`MaxTransfers`). |
| Text frame | 4 KiB |
| Data channel message | 64 KiB + 4 bytes. The stack assembles nothing larger. |
| Signaling message, queue | 64 KiB, 64 messages |
| Candidates waiting for a description | 64 per peer |

When `State` is full, the oldest finished transfers that hold no received file
make room, so a device that offers and cancels over and over cannot fill it.
When nothing can go, offers are declined and `Send` returns `ErrTooMany`.

A device that breaks the format or sends more than a burst allows (offers, text
frames, connection messages, file data nobody accepted) is held back: its link
shows `slow` for five seconds and what is over the rate is dropped or declined.
After three such faults in a minute it is barred for a minute
(`Limits.BarFor`): the link shows `blocked`, what ran with it fails with a
reason, and its messages are ignored. A device that joins and leaves over and
over is ignored the same way. The room's server has its own frame limit and
usually cuts a flooding socket first.

## Sign-in and the server

- The token is sent as `Authorization: Bearer` in the WebSocket upgrade, to
  `Config.URL` only. The address must be `wss`, or `ws` to the same computer,
  and must not carry a credential.
- A redirect is not followed. The token is not in `State`, in errors or in logs.
- The server ends a room with its own error and the room stops retrying:
  `ErrRefused`, `ErrSignedOut` (status 401), `ErrFull` (409), `ErrOver` (404,
  410) and `ErrElsewhere` when the same peer joined from another device.
- A lost connection is tried again for as long as the room is open, at most 15
  seconds apart. `State.Phase` is `reconnecting` and `State.Err` says what is
  wrong.
- When the server connection is lost while files run on healthy connections,
  this device does not join anew until they are through or a connection needs
  the server: joining anew makes the server announce that the device left.
- Whether a file survives that depends on the other side too. Another
  `extension/rtc/files` device shows the peer as `Away` and goes on until the
  file is through. A client that closes its connection when the room says
  `leave` ends the file, and it starts over.

Give each device a stable peer ID on the server (`rtc.Join.PeerID`). With IDs
the server makes anew for each socket, a device that reconnects looks like a
new one and its running files start over.

## Connections between devices

- Devices offer their own addresses first. A browser offers its local address
  as an mDNS name. The connection still forms without a relay in both
  directions, because the browser reaches the address the app offers.
- When no direct path is found, the files go through the relay the server
  lists (`iceServers` with a `turn:` entry). `Peer.Relayed` is true and
  `Peer.Reason` says so. The relay carries the bytes and cannot read them.
- Without a path and without a relay the link is `blocked` and `Peer.Reason`
  says that no relay is offered and to check local network access.
- A lost path is repaired on the same connection, so the files on it go on. Of
  two devices only the one that sorts first starts the repair at once. The
  other waits eight seconds for it and then starts it itself.
- A transfer waits `Limits.LinkGrace` (90 seconds) for a lost path and then
  fails with a reason. After a long loss the data channel can need up to a
  minute to send again.

<a id="phones"></a>

## Phones

**Background.** iOS stops an app moments after it left the screen. Android does
so later, or not while a foreground service runs. A stopped app sends and
receives nothing, and after `Limits.LinkGrace` the other device ends the file.
Call `Pause` when the app goes to the background and `Resume` when it returns:

```go
states, _ := events.SubscribeLifecycle() // nativeui.AppEvents
networks, _ := events.SubscribeNetwork()
go func() {
	transport := ""
	for {
		select {
		case state := <-states:
			if state == nativeui.Background {
				room.Pause()
			} else {
				room.Resume()
			}
		case status := <-networks:
			if transport != "" && status.Transport != transport {
				room.NetworkChanged()
			}
			transport = status.Transport
		}
	}
}()
```

`Pause` cancels nothing: transfers go on for as long as the system lets the app
run. `Resume` pings the server and keeps a connection that answers within three
seconds. It joins anew only when the server connection is dead, so a return to
the screen, such as from the system's file picker, does not make other clients
see this device leave. It has lost connections to other devices repaired and
ends the transfers whose connection did not survive, with the reason "the app
was stopped in the background and the connection was lost". A room that notices
by itself that its process was stopped for more than five seconds does the
same.

**Keep the screen on.** Ask for it while a file is on its way, with
`nativeui.ServiceRequest{KeepAwake: &keepawake.Request{Enabled: true}}`
([Android keep-awake](android.md#keep-awake), [UIKit keep-awake](../render/ios/docs/services.md#keep-awake)).
Native Android, UIKit (iOS/iPadOS), Win32 and the GPU windows offer it while the
transfer screen stays in the foreground; leaving the screen, locking the phone,
or switching apps releases keep-awake and can end the transfer as above.

**Another network.** `NetworkChanged` is for a move from Wi-Fi to mobile data
and back. The room does what `Resume` does: a server connection that still
answers is kept, a dead one is replaced, and a new path is looked for on the
same connection to each device whose path is down. The file goes on when a
path is found before `Limits.LinkGrace` is over.

**Addresses on Android.** Since Android 11 an app may not list its network
interfaces the way Go's `net.Interfaces` does. The WebRTC stack uses
`github.com/wlynxg/anet` there, which needs the linker flag `-checklinkname=0`.
`gofastr-native build` and `run` add it when the app depends on that module, so
nothing is to be done.

**Local network access.**

- iOS asks the person before an app reaches devices in the local network. Pass
  the question's text with `--ios-local-network-usage "…"` to
  `gofastr-native build` and `run`. Without the text, or when the person says
  no, direct paths in the same network fail.
- Android 17 needs the runtime permission `ACCESS_LOCAL_NETWORK` for apps that
  target API 37. The CLI neither declares nor requests it yet
  ([issue 449](https://github.com/DonaldMurillo/gofastr-native/issues/449)).
  Apps that target API 36 or lower keep access for now.
- In both cases the room still tries through the relay and says so in
  `Peer.Reason`. Without a relay the link is `blocked` and the reason names
  local network access.
- The stack only looks mDNS names up. On iOS that needs the multicast
  entitlement and on Android a multicast lock. Without them a name is not
  resolved and the connection forms the other way round, as above.

## Picking, saving and sharing on phones

- **Pick** with `files.StreamPick` and send `rtcfiles.FromHandle(result.Handle)`.
  Set `MaxBytes` to your limit, such as `rtcfiles.DefaultMaxFileBytes`. The
  renderer copies the picked file into the app's private storage in 32 KiB
  pieces: that copy is what the handle reads, and it is gone once the handle is
  closed. Keep the handle open until the transfer is over.
- **Pictures and videos** from the photo library come from
  `photos.MediaPickRequest` ([media library](photos-services.md)): each item of
  `FileResult.Media` has a `Handle`, sent the same way.
- **Save** a received file with `files.StreamExport`: return
  `nativeui.FileRequest{StreamExport: &export}` with `export := file.Export()`.
  The bytes go from the room's folder to the place the person chose in 32 KiB
  pieces. Remove the room's copy afterwards with `file.Remove()`.
- **Share** a received file with
  `sharing.Request{StreamFiles: []sharing.StreamFile{sharing.StreamFileFromHandle(handle)}}`
  and `handle, err := file.Handle()`. The handle reads the file in the folder
  without a second copy. Close it before `Remove`.

A 2 GiB file went through this path in a test on Linux: in through the file
bridge as a picked file, over the data channel, and out through the bridge as
an export, with 23 MiB of heap in use at most.

Limits that remain:

- A picked file is on disk twice while its transfer runs: the original and the
  app's private copy. The renderers make that copy because a picker's grant
  does not outlive the pick.
- Streamed sharing takes at most 64 MiB together (`sharing.MaxStreamBytes`),
  native Android copies shared files into its cache first, and UIKit has no
  streamed sharing. Larger files, and all files on iOS, are saved with
  `StreamExport`.

## Terminal and desktop programs

```go
source, err := rtcfiles.FromPath("/path/to/report.pdf")
ids, err := room.Send(peerID, source)
// ...
fmt.Println("saved to", transfer.File.Path())
```

`Config.Dir` defaults to `gofastr-rtc-files` in the user's cache directory.

## Example

`examples/devicefeatures` has the screen **Send a file to a device**
(`featuresnative/sendfile.go`): it joins a room, sends a picked file to the
other device, accepts offered files and saves a received one.

## Measured

On Linux, both devices in one process over loopback, with the hash checked on
both sides (`RTCFILES_BIG=1 go test ./extension/rtc/files -run TestOneGiBOverLoopback -v`):

| Size | Time | Speed | Heap in use, peak | Resident memory, peak |
| --- | --- | --- | --- | --- |
| 1 GiB | 10.0 s | 102 MiB/s | 20.6 MiB | 54 MiB |
| 2 GiB | 22.1 s | 93 MiB/s | 23.3 MiB | 56 MiB |

The package and the WebRTC stack add about 8.8 MB to a stripped Go binary for
android/arm64, about 3 MB compressed. That was measured on a Go program built
with CGO off, not on a packaged app.

## Verification

`go test -race ./extension/rtc/files` runs two and three rooms against a
`battery/rtc` server in the process, a peer written by hand that breaks the
format, a TURN relay in the process, and, where Chrome is installed, a page that
speaks the format in plain JavaScript in both directions with its addresses
hidden behind mDNS names.

**NOT RUN**: an iOS simulator, an Android emulator and physical phones. That
includes the system stopping an app in the background, a real move between
Wi-Fi and mobile data, the local network prompt on iOS, Android 17, the system
pickers and the share sheet. The package compiles for `ios` and `android` with
CGO off.
