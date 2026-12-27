# Security

**Nobody independent has reviewed sovmesh.** The encryption is WireGuard, in the implementation of its own authors. Everything around it is new: joining, finding a way, the hub and the PIN. Do not rely on it yet where a mistake would be dangerous.

## What is protected

- All traffic between your devices is encrypted. Networks and providers in between see that your devices exchange packets, when, how many, and with which addresses. They do not see the content.
- Recording the traffic today and breaking it later with a quantum computer does not help, once both sides have version 0.8 or newer. The app shows it for each device. The proof of who is who still rests on WireGuard's classical keys, which only matters once such a computer exists.
- Nobody can join without a code from your hub. A code works once, for 15 minutes.
- Private keys stay on the device that made them.
- The service on Linux runs as its own user with a single right, managing network interfaces. Only root and users that you allowed can change its settings. Every program of such a user can do it too: leave the mesh, join another one, send the traffic of this computer through home, and on the hub let new devices in.
- On Windows the service runs with full system rights, because the network driver needs them. Its program and its keys lie where only administrators can write, and it asks Windows who is at the other end before it obeys. Windows answers with the number of a program, and gives such numbers out again. sovmesh therefore does not rely on it: each command needs a ticket from a named pipe, where Windows tells for certain which user is at the other end. A ticket is good for one command.

## What you should know

- **The hub is the heart.** It decides who belongs to your network. Whoever controls it can let devices in and send them wrong information. Keep it up to date.
- **Traffic that goes through the hub is readable there.** It is encrypted up to the hub, and again from there on. Direct traffic never passes the hub. The app shows which way is in use.
- **Your devices trust each other, unless you limit them.** Without a limit every device can try every port of every other device that lets it in. For guests, set a limit when you add them.
- **A limit is enforced by the receiver.** It holds as long as your own devices run the real program. A limited device still sees the name of the hub, and those of the devices it may reach. "Home network" does not include the hub itself, for which it needs `hub`.
- **Internet through home** hides your traffic from the Wi-Fi you are in, not from your provider at home and not from websites. While it is on and home is not reachable, there is no internet, on purpose. On Android there can be a gap of a moment while you switch it, or while the app starts. The system setting "Block connections without VPN" closes it for everything but the lookup of names, which some versions of Android let through.
- **Internet through home on Linux is closed all around.** While it is on, the firewall of the system (nftables) refuses everything that would go past home, IPv6 and questions for names included. That holds from before the network comes up until the computer is off, also during a crash or an update of sovmesh. Only the network around you stays reachable, such as a printer, and everything in it can see that you are there. Programs with the rights of an administrator can change the firewall, and a computer whose service is uninstalled is open again.
- **On Windows it is closed all around too**, with the filters that the Windows firewall is built on (Windows Filtering Platform). They stay over a crash, an update and a restart. Between the first moment of a restart and the start of the filter service of Windows we have no influence. Virtual machines and WSL 2 on the same computer have a network of their own. They normally follow the way of the computer, but the filters do not check them.
- **On macOS it is closed too**, with the packet filter that is part of the system (pf). It stays during a crash and an update of sovmesh. After a restart of the computer there is a moment before our service starts in which programs can go past home. macOS offers no earlier place. If another program has replaced the rules of pf, sovmesh says so and does not send the internet through home.
- **A login page** in a hotel cannot open through home. “Pause” in the app, or `mesh use internet pause`, lets everything go the usual way for 5 minutes. In that time the Wi-Fi sees as much as it would without sovmesh.
- **If home is gone for good** and you want your internet back: switch it off in the app, or run `sudo mesh use internet off`. That also works when the service does not run.
- **A hostile Wi-Fi** cannot take over the addresses of your mesh while sovmesh is running. While it is switched off, `10.77.0.1` in a browser goes wherever the network leads it. With "Home network" switched on, a Wi-Fi made to look like your home does not get what you send to your printer or router: the device believes that it is at home only if the hub answers within 3 milliseconds. Somebody whose connection to your home is that short, such as a neighbour with the same provider, could still deceive it. `mesh use home always` rules that out too, everything for the home network then goes through the hub.
- **Home network:** devices that may use it reach everything there, also things that have no password. Limited devices may not, unless you allow it.
- **Web pages on your computers are listed for your other devices**, from version 0.14 on also those of laptops and desktops. The list opens nothing: whoever sees a page there could reach it before. But programs that you try out appear in it too, some without a password. Switch it off in the settings of that computer, or with `mesh services off`. Limited devices see only what they may open.
- **Files** are accepted from every device that may reach the receiver, without asking. They never replace existing files, and never fill the disk.
- **The log** on each device tells which of your devices was where and when, but no websites, codes, PINs or keys. Only people who may manage the mesh can read it. The report leaves out names and public addresses.
- **A code is a key.** Whoever sees the QR code and is faster than you can join. If your own device then says that the code is used up, look at the list of devices and remove the stranger. The code that a television shows is harmless by itself. But whoever sees it can invite the television into another network, so look at the names it shows after joining.
- **An old copy of the hub's settings** can lock your devices out, because it holds old secrets. If you ever restore `hub.json`, delete the part `"secrets"` in it first.
- **An outside server**, normally one of Cloudflare, tells the hub its IPv4 address. The hub asks at every start, and behind some routers again up to four times an hour. The server learns your public address and when a hub runs there, but no names and no traffic. `mesh stun none` forbids it.
- **Updates** are signed with a key that only the maintainer of the project has. A device takes nothing without that signature, wherever the file comes from, and never an older version than its own. So somebody who controls the network or the files at GitHub cannot give you a wrong program. They can keep news about a new version from you. Whoever has the key, or can change how releases are built, could reach every device that installs updates. The key is kept as a secret at GitHub, which builds the releases and gives the key only to a release that the maintainer has approved. So this rests on the maintainer's account there. "Tell me" gives you time to hear about a problem first, "Install by itself" gives you security fixes sooner.
- **GitHub** sees the address of each device that asks for new versions, once a day. `mesh update off` stops that.
- **The hub answers strangers in one case.** It tells anybody who asks from which address the question came, because your devices need this. The number of answers is limited. Everything else stays silent for strangers.

## If you lose a device

Remove it on the hub: `sudo mesh remove NAME`, or in the app. The hub shuts it out at once. Your other devices follow as soon as they hear from the hub, normally within a second. One that has no connection to the hub at that moment goes on trusting it until then.

If that device was allowed to add others, it still needs the PIN each time. The hub checks the PIN, stores it only as a slow hash, and stops listening to the device after 5 wrong tries, first for 15 minutes, then longer each time up to a day. On Android the PIN can be kept behind the fingerprint. The phone's secure hardware then holds the key, and adding another finger makes it useless. The PIN does **not** stop the finder from using the network itself. Only removing the device does.

If you lose the hub, set up a new one and let all devices join again.

## Reporting a problem

Please do not open a public issue for a security problem. Use [Report a vulnerability](https://github.com/jehadbaeth/sovmesh/security/advisories/new) on GitHub, which only the maintainers can read. This is a project of one person in their free time, so an answer may take some days.
