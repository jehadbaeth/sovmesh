# Security

**Nobody independent has reviewed sovmesh.** The encryption is WireGuard, in the implementation of its own authors. Everything around it is new: joining, finding a way, the hub and the PIN. Do not rely on it yet where a mistake would be dangerous.

## What is protected

- All traffic between your devices is encrypted. Networks and providers in between see that your devices exchange packets, when, how many, and with which addresses. They do not see the content.
- Recording the traffic today and breaking it later with a quantum computer does not help, once both sides have version 0.8 or newer. The app shows it for each device. The proof of who is who still rests on WireGuard's classical keys, which only matters once such a computer exists.
- Nobody can join without a code from your hub. A code works once, for 15 minutes.
- Private keys stay on the device that made them.
- The service on Linux runs as its own user with a single right, managing network interfaces. Only root and users that you allowed can change its settings.
- On Windows the service runs with full system rights, because the network driver needs them. Its program and its keys lie where only administrators can write, and it asks Windows who is at the other end before it obeys.

## What you should know

- **The hub is the heart.** It decides who belongs to your network. Whoever controls it can let devices in and send them wrong information. Keep it up to date.
- **Traffic that goes through the hub is readable there.** It is encrypted up to the hub, and again from there on. Direct traffic never passes the hub. The app shows which way is in use.
- **Your devices trust each other, unless you limit them.** Without a limit every device can try every port of every other device that lets it in. For guests, set a limit when you add them.
- **A limit is enforced by the receiver.** It holds as long as your own devices run the real program. A limited device still sees the name of the hub, and those of the devices it may reach.
- **Internet through home** hides your traffic from the Wi-Fi you are in, not from your provider at home and not from websites. While it is on and home is not reachable, there is no internet, on purpose. On Android there can be a gap of a moment while you switch it, or while the app starts. The system setting "Block connections without VPN" closes it.
- **Home network:** devices that may use it reach everything there, also things that have no password. Limited devices may not, unless you allow it.
- **Files** are accepted from every device that may reach the receiver, without asking. They never replace existing files, and never fill the disk.
- **The log** on each device tells which of your devices was where and when, but no websites, codes, PINs or keys. Only people who may manage the mesh can read it. The report leaves out names and public addresses.
- **A code is a key.** Whoever sees the QR code and is faster than you can join. If your own device then says that the code is used up, look at the list of devices and remove the stranger.
- **The hub answers strangers in one case.** It tells anybody who asks from which address the question came, because your devices need this. The number of answers is limited. Everything else stays silent for strangers.

## If you lose a device

Remove it on the hub: `sudo mesh remove NAME`, or in the app. It is shut out at once.

If that device was allowed to add others, it still needs the PIN each time. The hub checks the PIN, stores it only as a slow hash, and stops listening to the device after 5 wrong tries, first for 15 minutes, then longer each time up to a day. On Android the PIN can be kept behind the fingerprint. The phone's secure hardware then holds the key, and adding another finger makes it useless. The PIN does **not** stop the finder from using the network itself. Only removing the device does.

If you lose the hub, set up a new one and let all devices join again.

## Reporting a problem

Please do not open a public issue for a security problem. Use [Report a vulnerability](https://github.com/jehadbaeth/sovmesh/security/advisories/new) on GitHub, which only the maintainers can read. This is a project of one person in their free time, so an answer may take some days.
