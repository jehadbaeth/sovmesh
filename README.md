# sovmesh

**Your devices find each other. Nobody else is involved.**

Open your home server from the train. Send a photo from your phone straight to your laptop. Use the internet in a hotel as if you sat at home. sovmesh connects your computers and phones into one private, encrypted network, wherever they are, and one computer at home is all it needs.

Other tools for this come with a company in the middle, where you have an account, or ask you to rent a server with a public address and a domain. sovmesh needs neither:

- **No account and no rented server.** A computer at home introduces your devices to each other. There is no company that could see who belongs to your network, close your account or raise the price.
- **It works where home servers usually do not.** Many providers give several homes one shared IPv4 address, so nobody can call you from outside. sovmesh finds the way in by itself on many of these connections, and uses IPv6 where there is any. [This is how.](docs/HOW-IT-WORKS.md#how-devices-find-each-other)
- **Direct, not through a detour.** Two devices talk straight to each other whenever their networks allow it. If not, your own home passes the traffic on, never a stranger.
- **Made for people, not only for administrators.** Scan a code and you are in. The app says in plain words what works, what does not, and what to do about it.
- **Ready for later.** WireGuard encrypts everything, and a second key exchange (ML-KEM-768) protects what is recorded today from the quantum computers of tomorrow.
- **Honest.** The code is open under the MIT licence, and [the documents](docs/SECURITY.md) also say what is not protected.

> **Please know:** sovmesh is young. The author uses it on Linux, Android and Windows, but it has been tried on few computers so far, and on macOS only by automatic tests. Nobody independent has reviewed the security yet, please read [what that means](docs/SECURITY.md).

<p><img src="docs/images/map.png" height="330" alt="A map of the mesh: home in the middle, green lines for direct connections, amber ones through home"></p>
<p><img src="docs/images/services.png" height="330" alt="Web pages of the home server, the favourites as tiles on top"> <img src="docs/images/phone.png" height="330" alt="The same on a phone"></p>
<p><img src="docs/images/desktop.png" height="330" alt="One device with its latency, next to the map"></p>
<p><img src="docs/images/tv.png" height="270" alt="The app on a television"></p>

## What it does

- Your phone reaches your home server, your laptop reaches your desktop, from any network.
- Every device has a name: `http://laptop.mesh`.
- Devices talk directly to each other whenever the networks between them allow it. The app shows it on a map: green lines are direct, amber ones go through home, and dots run along them while data flows.
- The web pages on your computers and your home server appear by themselves, with their pictures. Your favourites are on top, one tap or one key away.
- A new device joins with a QR code that works once.
- Send files of any size straight to another device, on Android from the share menu. They go on where they stopped.
- In a hotel or café, send all your internet traffic through home, or reach the printer and the router there.
- Give a guest one service for a week, and nothing else.
- When something does not work, the network check says why, and what you can do.
- The apps speak English, German and Arabic. The command line and the installers speak English only. If a sentence sounds wrong, [the language files](ui/res/lang) are easy to correct.

You need one computer at home that is always on, such as a small server or an old laptop. sovmesh calls it the **hub**, or in the app the meeting point.

## Compared with others

These are good projects, and for many people one of them is the better choice. The difference is who runs the part in the middle.

| | sovmesh | Tailscale | Headscale | NetBird, self-hosted | ZeroTier |
|---|---|---|---|---|---|
| Who introduces the devices | your computer at home | the company | your server | your server | the company |
| Account with a company | no | [yes](https://tailscale.com/docs/integrations/identity) | no | no | yes, unless you run your own controller |
| What you have to run | one computer at home | nothing | [a server with a public address and HTTPS](https://github.com/juanfont/headscale/blob/main/docs/setup/requirements.md) | [a public server and a domain](https://github.com/netbirdio/netbird#quickstart-with-self-hosted-netbird) | nothing |
| When there is no direct way | through your home | through the company's relays or your own | through Tailscale's relays or your own | through your server | through the company's servers |
| Protection from quantum computers | yes | [yes, since 1.106](https://tailscale.com/docs/concepts/post-quantum-cryptography) | depends on the apps of Tailscale | [yes, to be switched on](https://netbird.io/knowledge-hub/the-first-quantum-resistant-mesh-vpn) | [in a plan of its own](https://www.zerotier.com/pricing) |
| iPhone | not yet | yes | yes | yes | yes |
| Experience | **new, one author, no independent review** | years, very many users | years | years | years |

**Take another one** if you have no computer that is always on, if you need an iPhone app today, if you manage a company, or if a fault would be dangerous. As of December 2026. If something is wrong here, please [tell us](https://github.com/jehadbaeth/sovmesh/issues).

## How it works

```mermaid
flowchart LR
    phone["📱 Phone<br/>on mobile data"]
    laptop["💻 Laptop<br/>in a café"]
    subgraph home["Your home"]
        router["Router"] --- hub["🏠 Hub<br/>always on"]
    end
    phone -. "1. where is the laptop?" .-> router
    laptop -. "1. where is the phone?" .-> router
    phone <== "2. direct, encrypted" ==> laptop
```

1. Each device keeps in touch with your hub, which knows where the others are at the moment.
2. The hub tells two devices to call each other at the same moment. That opens the way through both routers, and from then on they talk directly.
3. If a network does not allow that, the traffic goes through your hub instead. Slower, but it works.

The encryption is [WireGuard](https://www.wireguard.com), with an additional key exchange that protects against future quantum computers. [How devices find each other](docs/HOW-IT-WORKS.md#how-devices-find-each-other) tells the whole dance step by step.

## Install

Get the files from the [releases page](https://github.com/jehadbaeth/sovmesh/releases).

| System | File |
|---|---|
| Debian, Ubuntu, Mint | `.deb` |
| Fedora, openSUSE | `.rpm` |
| Arch, EndeavourOS, Manjaro | `.pkg.tar.zst`, with `sudo pacman -U FILE` |
| A server without a screen, also ARM | `linux-amd64.tar.gz` or `linux-arm64.tar.gz` |
| Windows 10 (1809) or newer, 64 bit | `windows-setup.exe` |
| macOS, a Mac with Apple silicon (M1 or newer) | `macos-apple-silicon.dmg` |
| macOS, an older Mac with Intel | `macos-intel.dmg` |
| Android 7.1 or newer, phones, televisions and Fire TV (Fire OS 6 or newer) | `.apk` |

1. **On the computer that is always on**, open sovmesh and choose “Make it the meeting point”.
2. **There**, choose “Add a device”. It shows a QR code.
3. **On your phone**, open sovmesh and scan it. On another computer, paste the code.

4. **On a television** with Android TV or Google TV, open sovmesh. It shows a code of its own. On your phone choose “Add a device”, then “It is a television”, and scan it. No typing with the remote control.

`SHA256SUMS` lists the checksums of all files.

**Windows shows a blue warning** that it does not know the publisher, because the setup program is not signed. Compare the checksum, for example with `certutil -hashfile FILE SHA256`, then choose “More info” and “Run anyway”.

**macOS refuses to open the app at first**, because Apple does not know the publisher. Compare the checksum with `shasum -a 256 FILE`, drag sovmesh into the folder Applications and try to open it once. Then allow it in System Settings, “Privacy & Security”, with “Open Anyway”. The service it sets up starts with the computer. To remove it, run `sudo mesh uninstall` in a terminal before you delete the app. The version for macOS is new and has only been tested on GitHub's machines (macOS 15 and 26), please [tell us](https://github.com/jehadbaeth/sovmesh/issues) how it goes.

**A television** has no simple way to open a file from the web. Allow “unknown apps” in its settings, and bring the `.apk` there with a file app and a USB stick, a download app, or `adb install FILE` from a computer. The app is new there and has been tested on an emulator of Android TV 16 only. Please [tell us](https://github.com/jehadbaeth/sovmesh/issues) how it goes on yours.

### Without a window

```
sudo ./mesh install          # sets up the background service
sudo mesh init               # on the computer that is always on
sudo mesh add laptop         # prints a code, works once, for 15 minutes
sudo mesh join               # on the laptop, it asks for the code
mesh status
```

On Windows leave out `sudo` and open the terminal with “Run as administrator”.

`mesh help` lists everything else, and `mesh install -show` tells what the installer would do without doing it.

### Adding devices from your phone

The hub has to allow it once, and you choose a PIN that the phone asks for each time:

```
sudo mesh pin
sudo mesh admin phone
```

In the app on the hub, both are in the settings and on the page of the device.

### Away from home

The hub offers two things only after you have allowed them there once, in the app or with:

```
sudo mesh share internet on      # devices may send all their internet traffic through home
sudo mesh share home on          # devices may reach the printer, the router and so on
```

Then each device decides for itself, with a switch in the app or `mesh use internet on` and `mesh use home on`. At home the device uses the network directly. If you never want that, say `mesh use home always`. If a hotel wants you to log in on a page first, press “Pause” or run `mesh use internet pause`.

### Guests and limits

Normally every device may reach every other one. You can limit a device, in the app or on the hub:

```
sudo mesh add -only "hub:8096" -days 7 anna     # a guest: only the media server, for a week
sudo mesh access tv hub:445,8096 internet       # a device you have already
sudo mesh access tv all                         # no limit any more
```

### Files

`mesh send laptop photo.jpg` sends a file, `mesh get` takes received ones out into the current folder. The apps put them into Downloads by themselves.

### Updates

sovmesh asks GitHub once a day whether there is a newer version. In the settings you choose what happens then: nothing (“Off”), a card in the app (“Tell me”, the default), or “Install by itself”. On a server:

```
sudo mesh update                 # installs the newest version
sudo mesh update check           # only looks
sudo mesh update install         # from now on by itself, or tell, or off
```

Before anything changes, the new and the old version are downloaded and their signatures checked. If the new one does not start or loses your mesh, the old one comes back by itself. Android always asks you before it installs.

### When something does not work

`mesh check` explains the network in plain words. `mesh log` shows in detail what the service has done, and `mesh report` makes a text for somebody who helps you, without public addresses and without the names of your devices and files. All three are in the apps too.

## What your home needs

- **A way in.** The devices must be able to reach the hub. For IPv6, allow UDP port 51900 to it in your router. For IPv4 behind a provider that shares addresses, it works if the router lets answers in from any address. Some routers do not, and then only IPv6 helps.
- **Optional: the port range** your provider gives your home, for example `mesh init -block 42100-42225`. It helps your devices find the hub again after its port has changed.

## Does it really need nobody else?

Your internet provider, yes. Apart from that there are two exceptions, and you can turn off both.

**The address of your home.** To find out your home's IPv4 address, the hub asks a public server, `stun.cloudflare.com`, at every start, and up to four times an hour behind routers that do not let your home call itself. That server sees the address, but no traffic and no names. `sudo mesh stun none` forbids it, `sudo mesh stun SERVER` chooses another one.

**New versions.** Once a day each device asks GitHub for them. GitHub sees the address of the device, but nothing about your mesh. `sudo mesh update off` stops it, or “Off” in the settings.

## Limits

- The hub has to be on. While it is off, devices cannot find each other.
- Waking a computer works only over a cable, and only if its BIOS and system are set up for it.
- After an update to 0.8 a device cannot go back to an older version without joining again, because of the additional keys.
- Up to 253 devices, one hub.
- The app for iPhone is missing.

The [roadmap](ROADMAP.md) has the rest.

## Where the name comes from

**Sov** is short for *sovereign*: ruling yourself, with nobody above you. **Mesh** is a network in which every device can talk to every other one directly. So a sovmesh is a network that belongs to you alone. You own the devices, you own the keys, and there is no company that could close your account, read along or raise the price.

The command is just `mesh`, because it is shorter to type.

## Build it yourself

`packaging/build.sh` makes the files for Linux and needs Go and a JDK 17 or newer. `packaging/build-windows.sh` makes the setup program on Windows. [AGENTS.md](AGENTS.md) has the map of the code, the tests and what we learned the hard way.

## Licence

MIT, see [LICENSE](LICENSE). It builds on [wireguard-go](https://git.zx2c4.com/wireguard-go) (MIT), [gVisor](https://gvisor.dev) (Apache 2.0) and others, whose licences come with every release. WireGuard is a registered trademark of Jason A. Donenfeld. This project is not connected to WireGuard.
