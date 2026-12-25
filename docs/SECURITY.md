# Security

**Nobody independent has reviewed sovmesh.** The encryption is WireGuard, in the implementation of its own authors. Everything around it is new: joining, finding a way, the hub and the PIN. Do not rely on it yet where a mistake would be dangerous.

## What is protected

- All traffic between your devices is encrypted. Networks and providers in between see that your devices exchange packets, when, how many, and with which addresses. They do not see the content.
- Nobody can join without a code from your hub. A code works once, for 15 minutes.
- Private keys stay on the device that made them.
- The service on Linux runs as its own user with a single right, managing network interfaces. Only root and users that you allowed can change its settings.
- On Windows the service runs with full system rights, because the network driver needs them. Its program and its keys lie where only administrators can write, and it asks Windows who is at the other end before it obeys.

## What you should know

- **The hub is the heart.** It decides who belongs to your network. Whoever controls it can let devices in and send them wrong information. Keep it up to date.
- **Traffic that goes through the hub is readable there.** It is encrypted up to the hub, and again from there on. Direct traffic never passes the hub. The app shows which way is in use.
- **Your devices trust each other.** Every device can try every port of every other device that lets it in. There are no finer rules yet.
- **A code is a key.** Whoever sees the QR code and is faster than you can join. If your own device then says that the code is used up, look at the list of devices and remove the stranger.
- **The hub answers strangers in one case.** It tells anybody who asks from which address the question came, because your devices need this. The number of answers is limited. Everything else stays silent for strangers.

## If you lose a device

Remove it on the hub: `sudo mesh remove NAME`, or in the app. It is shut out at once.

If that device was allowed to add others, it still needs the PIN each time. The hub checks the PIN, stores it only as a slow hash, and stops listening to the device after 5 wrong tries, first for 15 minutes, then longer each time up to a day. The PIN does **not** stop the finder from using the network itself. Only removing the device does.

If you lose the hub, set up a new one and let all devices join again.

## Reporting a problem

Please do not open a public issue for a security problem. Use [Report a vulnerability](https://github.com/jehadbaeth/sovmesh/security/advisories/new) on GitHub, which only the maintainers can read. This is a project of one person in their free time, so an answer may take some days.
