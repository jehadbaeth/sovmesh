# Roadmap

What people expect from an app like this, sorted by how much it helps. "Done" means built and tested, not only planned.

## Seeing what is going on

| Feature | Android | Command line | Desktop app |
|---|---|---|---|
| Devices with their real name and system | done | done | done on Linux |
| Direct, through home, or offline, in plain words | done | done | done on Linux |
| When an offline device was last seen | done | done | done on Linux |
| Live latency with a graph, on request | done | done, `mesh ping` | done on Linux |
| Traffic per device | done | JSON only | done on Linux |
| Version of each device | done | shown when it differs | done on Linux |
| Search, from ten devices on | done | | done |
| Notice when a device needs an update | done | `mesh status` | done |
| Updates from inside, with the old version as the way back | done, Android asks each time | done, `mesh update` | done |
| Notification when a chosen device goes offline | done | | done, while the app runs |
| Network check: IPv4, IPv6, kind of router, and what to change | done | done, `mesh check` | done |
| Report for asking for help, without private addresses | done | done, `mesh report` | done |

## Using it every day

| Feature | State |
|---|---|
| A page for services: favourites with their pictures, own order and names, search | done, separate on each device |
| The same favourites on all devices | idea |
| The apps in English, German and Arabic, as the system or chosen in the settings | done, the installers and the command line are English |
| A living map of the mesh, and one look for all apps | done, televisions have the colours but no map |
| Switch in the quick settings | done on Android |
| Copy and share an address | done on Android |
| Names instead of addresses, such as `http://homelab.mesh:3010` | done on Android and Linux |
| Services found automatically: every computer looks for web pages on itself, can be switched off there | done |
| Sending files between devices, also from the share menu | done |
| App for televisions (Android TV, Google TV), joined by scanning its code with the phone | done, tested on an emulator only |
| Rename a device or the hub | done |
| Switch on the home screen | done on Android |
| Turning on by itself away from home | not needed: it can stay on, at home your devices talk to each other directly |
| Wake a sleeping computer (Wake on LAN) through the hub | done, only over a cable |

## More networks

| Feature | State |
|---|---|
| Reach other things at home, such as a printer or a router, through one device | done, through the hub |
| Send all internet traffic through home, for hotel Wi-Fi | done on Android, Linux, Windows and macOS, on computers with a complete block of everything else |
| Choose Android apps that stay outside | done |
| A second hub that takes over | idea, large |

## Managing and safety

| Feature | State |
|---|---|
| Add a device by QR code | done |
| Remove a device | done |
| Add, rename and remove devices from the phone or another computer, if the hub allows it | done |
| Allow or block incoming connections on a computer | done on the command line for firewalld |
| Which device may reach which port | done |
| Limit a guest to one service and a number of days | done |
| Protection from future quantum computers | done |
| Fingerprint instead of the PIN | done on Android |
| PIN for adding, renaming and removing from other devices | done |
| Packages for Debian, Fedora and Arch, setup program for Windows, signed Android app | done |
| Notice about a new version inside the app | done, once another device of yours has it |
| Independent security review | needed before recommending it to others |

## Desktop app for Linux, Windows and macOS

Windows: setup program, service, names, tray icon and permission window are done. It is not signed yet, and choosing between several network cards works only on Linux.

macOS: disk image, service, names, menu bar icon and password window are done. It is not signed by a publisher that Apple knows, and has not been tried on a real Mac of a person yet.

One app for all of them. It only talks to the service over its local socket, so the connection does not depend on the window.

1. **First start.** Two large choices: "This computer is always on, make it the meeting point" and "Join with a code". Each checks what it needs and says in plain words what is missing, such as a rule in the router.
2. **Main window.** The same list and device page as on the phone.
3. **Add a device.** Shows the QR code and the time it has left, and says when the device has joined.
4. **Tray icon.** State, on and off, copy an address, open the window.
5. **Settings.** Start with the computer, incoming connections, port, provider's port range. An "Advanced" page has everything the command line has.

The service lets everybody read the status but only root change things. An app without a terminal needs a password window (polkit on Linux, a service right on Windows), or the installer names one user who may manage it.

### Toolkit

Compose Multiplatform. `ui/src` holds what both apps show: models, device list, latency graph, services. Its price is size: about 145 MB installed.

### State on Linux

Done: guided setup, joining, meeting point, list and device page, latency, services, adding with QR code, removing, on and off, tray icon, leaving. Missing: advanced settings.
