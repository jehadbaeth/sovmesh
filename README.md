# sovmesh

**Your own devices, your own network.** sovmesh connects your computers and phones into one private, encrypted network, wherever they are. No account, no rented server, nobody in between.

> **Please know:** sovmesh is young. The author uses it on Linux, Android and Windows, but it has been tried on few computers so far. Nobody independent has reviewed the security yet, please read [what that means](docs/SECURITY.md).

<p><img src="docs/images/desktop.png" height="360" alt="The app on a computer: a list of devices, and one of them with its latency"> <img src="docs/images/phone.png" height="360" alt="The app on a phone with the same devices"></p>

## What it does

- Your phone reaches your home server, your laptop reaches your desktop, from any network.
- Every device has a name: `http://laptop.mesh`.
- Devices talk directly to each other whenever the networks between them allow it. The app shows whether they do, and how fast it is.
- A new device joins with a QR code that works once.
- Send files of any size straight to another device, on Android from the share menu. They go on where they stopped.
- In a hotel or café, send all your internet traffic through home, or reach the printer and the router there.
- Give a guest one service for a week, and nothing else.
- When something does not work, the network check says why, and what you can do.

You need one computer at home that is always on, such as a small server or an old laptop. sovmesh calls it the **hub**, or in the app the meeting point.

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

The encryption is [WireGuard](https://www.wireguard.com), with an additional key exchange that protects against future quantum computers. [How it works](docs/HOW-IT-WORKS.md) explains the details.

## Install

Get the files from the [releases page](https://github.com/jehadbaeth/sovmesh/releases).

| System | File |
|---|---|
| Debian, Ubuntu, Mint | `.deb` |
| Fedora, openSUSE | `.rpm` |
| Arch, EndeavourOS, Manjaro | `.pkg.tar.zst`, with `sudo pacman -U FILE` |
| A server without a screen, also ARM | `linux-amd64.tar.gz` or `linux-arm64.tar.gz` |
| Windows 10 (1809) or newer, 64 bit | `windows-setup.exe` |
| Android 8 or newer | `.apk` |

1. **On the computer that is always on**, open sovmesh and choose “Make it the meeting point”.
2. **There**, choose “Add a device”. It shows a QR code.
3. **On your phone**, open sovmesh and scan it. On another computer, paste the code.

`SHA256SUMS` lists the checksums of all files.

**Windows shows a blue warning** that it does not know the publisher, because the setup program is not signed. Compare the checksum, for example with `certutil -hashfile FILE SHA256`, then choose “More info” and “Run anyway”.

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

Then each device decides for itself, with a switch in the app or `mesh use internet on` and `mesh use home on`. On Windows only the home network works, see [Limits](#limits).

### Guests and limits

Normally every device may reach every other one. You can limit a device, in the app or on the hub:

```
sudo mesh add -only "hub:8096" -days 7 anna     # a guest: only the media server, for a week
sudo mesh access tv hub:445,8096 internet       # a device you have already
sudo mesh access tv all                         # no limit any more
```

### Files

`mesh send laptop photo.jpg` sends a file, `mesh get` takes received ones out into the current folder. The apps put them into Downloads by themselves.

### When something does not work

`mesh check` explains the network in plain words. `mesh log` shows in detail what the service has done, and `mesh report` makes a text for somebody who helps you, without public addresses and without the names of your devices and files. All three are in the apps too.

## What your home needs

- **A way in.** The devices must be able to reach the hub. For IPv6, allow UDP port 51900 to it in your router. For IPv4 behind a provider that shares addresses, it works if the router lets answers in from any address. Some routers do not, and then only IPv6 helps.
- **Optional: the port range** your provider gives your home, for example `mesh init -block 42100-42225`. It helps your devices find the hub again after its port has changed.

## Does it really need nobody else?

Your internet provider, yes. Apart from that there is one exception, and you can turn it off: to find out your home's IPv4 address, the hub asks a public server, `stun.cloudflare.com`, at every start and behind some routers again and again. That server sees the address, but no traffic and no names. `sudo mesh stun none` forbids it, `sudo mesh stun SERVER` chooses another one.

## Limits

- The hub has to be on. While it is off, devices cannot find each other.
- Internet through home does not work on Windows yet. We could not make sure that nothing goes past home there, so the app refuses it.
- Waking a computer works only over a cable, and only if its BIOS and system are set up for it.
- After an update to 0.8 a device cannot go back to an older version without joining again, because of the additional keys.
- Up to 253 devices, one hub.
- macOS and iPhone are missing.

The [roadmap](ROADMAP.md) has the rest.

## Where the name comes from

**Sov** is short for *sovereign*: ruling yourself, with nobody above you. **Mesh** is a network in which every device can talk to every other one directly. So a sovmesh is a network that belongs to you alone. You own the devices, you own the keys, and there is no company that could close your account, read along or raise the price.

The command is just `mesh`, because it is shorter to type.

## Build it yourself

`packaging/build.sh` makes the files for Linux and needs Go and a JDK 17 or newer. `packaging/build-windows.sh` makes the setup program on Windows. [AGENTS.md](AGENTS.md) has the map of the code, the tests and what we learned the hard way.

## Licence

MIT, see [LICENSE](LICENSE). It builds on [wireguard-go](https://git.zx2c4.com/wireguard-go) (MIT), [gVisor](https://gvisor.dev) (Apache 2.0) and others, whose licences come with every release. WireGuard is a registered trademark of Jason A. Donenfeld. This project is not connected to WireGuard.
