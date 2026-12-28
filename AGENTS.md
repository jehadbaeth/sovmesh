# Notes for agents

Read this first. It holds what the code alone does not tell you.

## Goal

A mesh VPN between one person's devices that owes nothing to anybody but the internet provider. No rented server, no account, no public relay. Do not suggest a VPS. The users include people who are not technical.

Decided:

- Order of work: Linux, Android, Windows, macOS.
- The app creates its network interface itself. Nobody should need a script or a terminal for daily use.
- Linux, Windows and macOS get a GUI that guides through setup and shows the status. The command line stays, with a flag for everything.
- MIT licence. **Never copy code from STUNMESH-go**, which is LGPL. The project began as an experiment on top of it, and `udp/` was written new to replace its last part.
- Small commits. No mention of AI tools in commits or pull requests.
- No private data in the repository: no real addresses, host names, keys or MAC addresses. Use 192.0.2.0/24, 198.51.100.0/24 and 2001:db8::/32 in examples.

## Map

| Path | Content |
|---|---|
| `udp/` | The two UDP sockets: WireGuard packets, STUN question, single packets with a low TTL |
| `engine/route.go` | Between WireGuard and the system. Picks direct path or hub for each packet, forwards on the hub |
| `engine/pathbind.go` | Tries all addresses of a peer at once, "races" |
| `engine/hub.go` | What devices ask the hub once a second. Orders races |
| `engine/members.go` | Devices, one-time codes, joining and removal |
| `engine/node.go` | A device: contact with the hub, races, checks, network changes |
| `engine/ways.go` | A computer with several network cards: probes every way to the hub and leaves a bad one |
| `engine/idle.go` | What an unused phone does not send |
| `engine/manage.go` | Adding, removing and renaming devices, also from devices that the hub allows to |
| `engine/pin.go` | The PIN such a device needs, checked and counted on the hub |
| `engine/names.go` | Names such as `laptop.mesh`, and the root helper that writes them to `/etc/hosts` |
| `engine/dns.go` | On phones: answers `.mesh` names and passes all other questions on |
| `engine/selfstun.go` | How the hub learns and keeps its own external port |
| `engine/daemon.go` | The background service and its local socket, which every UI uses |
| `engine/place_*.go`, `engine/peercred_*.go` | Where the service keeps its things, and who is calling, on each system |
| `engine/tun_*.go`, `bbr_linux.go` | The network interface of each system |
| `cmd/mesh/` | Command line, `setup_linux.go` and `setup_windows.go` install the service |
| `android/` | The Android app. `mobile/mobile.go` is the engine as it sees it |
| `engine/reception.go` | How a television gets its invitation from a phone. `Tv.kt` and `Boot.kt` in the app are for televisions |
| `engine/logbook.go` | `detail(area, ...)` writes to the log that people can read. Never codes, PINs, keys or visited websites |
| `engine/quantum.go` | Secrets from ML-KEM-768 for the handshakes |
| `engine/rules.go` | What a limited device may reach, enforced by the receiver |
| `engine/files.go`, `space_*.go` | Files between devices, on port 28700 of a built-in stack |
| `engine/services.go`, `engine/icon.go`, `engine/wake.go` | Web pages on each computer and their pictures (`pages`), what the hub has heard and checked of them (`toldPages`), Wake on LAN |
| `ui/src/.../Shelf.kt`, `Services.kt`, `Frame.kt` | Favourites and names of the services, their page, and the three places of the apps |
| `ui/src/.../Look.kt`, `MeshMap.kt`, `Icons.kt` | Colours and letters of all apps, the living map, our signs |
| `ui/src/.../Words.kt`, `ui/res/lang/*.po`, `ui/words.py` | The languages of the apps, see below |
| `engine/check.go` | The network check in plain words, and the report |
| `engine/gateway.go` | On the hub: the way to the internet and the home network, without rights of the system |
| `engine/use.go`, `engine/routes_*.go`, `engine/reject.go` | On a device: whether it uses that way, and the routes for it |
| `engine/block_linux.go`, `names_local.go`, `early_linux.go` | Nothing may go past home while the internet goes through it, from before the network starts (`mesh-block.service`) |
| `engine/block_windows.go`, `outer_windows.go`, `routes_darwin.go` | The same on Windows (WFP) and macOS (pf). Our own sockets name the real network card there, because the default route leads into the mesh |
| `engine/client.go` | The engine inside an app. `Ask` takes the same commands as the socket |
| `engine/about.go` | Names, systems, status and ping for every UI |
| `ui/src` | What the Android and the desktop app share: `Api.kt` (all commands), models and most screens |
| `desktop/` | The app for Linux, Windows and macOS. `JavaTray.kt` and the `WINDOWS` and `MAC` branches are what differs. `build.sh`, `install.sh`, `test.sh`. It only talks to the service, `engine/settings.go` decides who may change things |
| `packaging/` | Linux packages, licences, the Android signing key, the version check |
| `docs/` | Design and security for readers. Keep them true when the code changes |
| `ROADMAP.md` | Features, their state, and the plan for the desktop app |
| `test/` | Tests with the real kernel in private namespaces |

## How it works

Addresses: `10.77.0.ID` is what apps use, the hub has ID 1. On the direct path the same packet travels as `10.78.0.ID` to `10.76.0.ID`, because WireGuard ties a source address to one peer. One goes up by one, the other down, so checksums stay valid. Both paths are always accepted and the sender alone picks. `10.79.0.ID` carries our own traffic with the hub in a built-in TCP stack, so a firewall on the system cannot cut a device off.

A race: the hub tells both devices to start in 2.5 s. For 3 s they send packets with TTL 4, which open their own NAT but die before the other one. Then full packets go to every known address. Only the device with the lower ID starts the WireGuard handshake.

The hub behind provider NAT: two extra sockets ask each other and the tunnel port for their external addresses. This keeps the ports open and needs no outside server.

A network change: for 2 s every packet goes to all addresses of the hub. The first copy to arrive wins, the others are dropped as repeated.

Battery: an unused phone asks the hub one question, which the hub holds until there is news (`hub.hold`). After 2 minutes without traffic its direct paths rest, and the first packet of an app wakes them.

## Lessons that cost time

- The routing table prefers the network that a target is directly in, even over bad Wi-Fi next to a good cable. Hence `ways.go`.

- Two WireGuard handshakes at the same moment cancel each other and cost 10 s.
- wireguard-go checks for repeated handshakes before it takes its lock. Copies that arrive together break the session, so `pathBind.Open` filters them.
- A packet that arrives at a strict NAT too early makes it change the port. Hence the low TTL first.
- Packets with a low TTL do not keep a port open. Answered ones do.
- Trying a whole port block often in a row broke IPv4 on a phone hotspot. Known port first, one search, then five minutes of rest.
- Addresses must be read when a race starts, not when it is ordered.
- A device must choose its paths again when the network changes, even if the old path works. Otherwise it stays on mobile data at home.
- After a restart the hub does not know old sessions and cannot say so. WireGuard waits 15 s, `greetHub` does not.
- CUBIC is about half as fast as it could be at 0.2 % packet loss. The mesh route uses BBR.
- The router in front of the hub matters more than anything else. Some block unknown senders on IPv4, some have no IPv6.
- When testing with a phone hotspot, compare the external address first. The phone may share its home Wi-Fi instead of mobile data.
- A gVisor connection needs RACK turned off (`netstack.go`), or it crawls after a burst of losses.

- The device of wireguard-go for the built-in stack closes a channel that may still be written to, which ends the program. `stackTun` in `netstack.go` replaces it.
- The built-in stack holds a lock while it waits for us to take a packet. Whoever reads from it must go on until it is closed, or closing hangs.
- On Android a VPN with a DNS server gets all questions of the phone, not only ours.
- Java's own tray icon gets no clicks on KDE. `Tray.kt` talks to the desktop over D-Bus, which also keeps the app from running twice. Test it on a private bus (`test.sh` does), or it reaches the app of the person at the computer.
- A hidden Compose window does not run its effects. What has to bring it back belongs outside of it.
- The launcher that Arch's JDK 21 packs crashes in a short helper process at every start ("pure virtual method called"). The app itself is not affected.
- gVisor drops packets whose sender looks like one of its own addresses. A stack that takes packets for every address must therefore not have `HandleLocal`, see `gateway.go`.
- `ip route add default via X` without `dev` asks the routing rules where X is, also ours. Tests must name the device.
- With policy routing, let our own marked packets take the usual way with the first rule. "All others go into the mesh" as the only rule sent our own packets there too.
- Of a connection of an ordinary program one end can have any port, also ours. Look at both ports before you take a packet (`ownTraffic`).
- What the service leaves in the system after a stop must not get in the way of an older version. Rules that it does not know once cut it off. `ReleaseMesh` runs on SIGTERM.
- A unit that has to run before the network must not get into a circle, or systemd leaves out some other unit, such as SSH. `DefaultDependencies=no`, and look for "ordering cycle" in the journal of several distributions.
- When a limit starts, open connections must end. Only a first packet (SYN) may start a flow.
- While a VPN carries all traffic, Android lets its apps receive only through it. The VPN app is an exception, but Android forgets that when the app is updated (`dumpsys connectivity trafficcontroller` shows `IIF_MATCH` for our number, and `/proc/net/udp` counts drops). So the app excludes itself with `addDisallowedApplication`.
- In the tests for Android, `uiautomator` also reports what lies behind the keyboard. Close the keyboard before tapping.
- On Windows a file cannot be read while it is being replaced, nor replaced while somebody reads it, and in between it can be missing for a while. Both sides have to try again (`patiently`).
- Fire OS 6 is Android 7.1 (API 25). `lint` stops a release that calls something newer without asking for the version first.
- Things move only when something has changed, and dots only while data flows (`Pulse`). An endless animation costs processor time in a window that is open all day. `LocalCalm` is on when the person asked the system for less motion.
- In Compose, a change often replaces the screen that asked for it and cancels its coroutines. Start changes from `AppState`, not from the screen.

## Languages

The English text is the key: `t("Add a device")`, with `%s` for names and `tn(one, many, n)` for counted things. Never put a sentence together from pieces, and never compare a translated text. States such as "direct" stay English inside.

The engine, the logs and the command line speak English only. The apps translate the messages of the engine with `say()`, which finds the pattern again: `%d` is a number, `%s` a name that stays as it is, `%v` and `%w` another message that is translated too. So write messages as one plain literal in `errors.New`, `fmt.Errorf` or `fmt.Sprintf`.

After a change run `ui/words.py --add` and fill in what it has added. It also runs on GitHub, and `TECHNICAL` in it names the messages that nobody has to translate. Arabic runs from right to left: look at the pictures of `desktop/test.sh` (`ar-*.png`), and use `start` and `end`, never left and right. Buttons in a line belong in a `FlowRow`, because German words are long.

## Lock order

`daemon.managing` (one change to the list of devices at a time) or `daemon.pinning` (one PIN at a time), then `hub.mu`, then `daemon.mu`. A joining device takes the first and calls into the second. So `daemon` must not touch the hub while it holds its own lock once the hub is listening.

## Windows

The service is called `sovmesh` and runs as LocalSystem from `C:\Program Files\sovmesh`. Keys and the diary `mesh.log` are in `C:\ProgramData\sovmesh\state`, the socket is in `run` next to it. `packaging/sovmesh.iss` is the setup program. `packaging/test-windows.ps1` tests all of it on GitHub's machine, with the real driver, a user without rights, an update, a crash and removal. Start the workflow "release" by hand on a branch to run it.

## Tests

```
go vet ./... && go test -race ./...
GOOS=windows go vet ./...
ui/words.py
CGO_ENABLED=0 go build -o build/mesh ./cmd/mesh
test/nettest.sh build/mesh
test/daemontest.sh build/mesh
test/pagestest.sh build/mesh
test/hometest.sh build/mesh
test/v4test.sh
test/detourtest.sh build/mesh
test/abusetest.sh build/mesh
desktop/test.sh build/mesh [FOLDER FOR PICTURES]
```

`test/fast.sh` runs the Go tests of the engine in parallel in about a minute.

The scripts in `test` need no root and do not touch the system. They need unprivileged user namespaces. `nettest.sh` checks BBR only when the module is loaded.

For a bug, write the failing test first. Several faults here looked like bad networks and were our own.

## Releases

1. Change the version in `engine/about.go`, `desktop/.../Service.kt` and `android/app/build.gradle.kts` (there also `versionCode`). `packaging/check-version.sh` compares them.
2. Rehearse: start the workflow "release" by hand. It builds and tests everything, signs the Android app with a throwaway key and publishes nothing.
3. Push a tag such as `v0.6.0`. The workflow makes a draft, and the owner publishes it.

The workflow signs the list of files (`release.json`) with the secret `UPDATE_KEY`, see `packaging/sign`. It is in the environment `release`, so the owner has to approve the last job of each release on its page. The public half is in `engine/release.go`. To replace the key, first release a version that knows both.

**Updates:** `engine/update.go` decides and `Installer.Run` does it, with a way back. The service only asks. On Linux it cannot do more: `mesh-update.path` wakes `mesh-update.service`, which removes the wish first, because systemd also calls when the file goes away. On Windows and macOS a copy of the program does it, which must not be called mesh.exe or sovmesh.exe. `packaging/test-update.sh` updates a real service on all three systems, only on GitHub. On Android the engine fetches and checks the file, and `Update.kt` hands it to Android.

The Android key belongs to the owner, who makes it with `packaging/new-android-key.sh`. Never ask for it or its password.

The project was called homemesh before 0.6. That name stays in three places on purpose: the key for probes (`ways.go`), reading old `/etc/hosts` blocks, and `desktop/install.sh`.

## Known limits

- Ports 28700 to 29699 of a mesh address: the service takes connections between 28700 and that range for itself.
- A device that goes back to a version below 0.8 has to join again, because the hub expects its secret.
- macOS: a socket that names its card finds no way once there are more exact routes elsewhere, so `outerCard` adds a default route of the card (RTF_IFSCOPE). Tests run only on GitHub: `packaging/test-macos.sh`.
- Windows: the block does not look at packets of virtual machines and WSL 2, which are forwarded and not sent by a program.
- On Windows, never wait for the end of a local (AF_UNIX) connection. The news of the close is sometimes lost. Answers of the service tell their length, see `engine/measured.go`. Who gives a command is decided by a ticket, see `engine/ticket_windows.go`.
- Internet through home knows only IPv4.

- The hub cannot learn its external address if its router does not let it reach itself from inside.
- When the home IPv4 address is unknown, the hub asks a public STUN server, unless its owner forbids it (`mesh stun none`).
- A used code gives a vague message, because the hub no longer talks to its key.
- Loss is only measured on the ways to the hub, and only on Linux. A direct path between two devices follows the routing table.
- Android: routing options such as BBR are not available to apps.
