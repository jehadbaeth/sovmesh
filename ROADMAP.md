# Roadmap

What people expect from an app like this, sorted by how much it helps. "Done" means built and tested, not only planned.

## Seeing what is going on

| Feature | Android | Command line | Desktop app |
|---|---|---|---|
| Devices with their real name and system | done | done | planned |
| Direct, through home, or offline, in plain words | done | done | planned |
| When an offline device was last seen | done | done | planned |
| Live latency with a graph, on request | done | done, `mesh ping` | planned |
| Traffic per device | done | JSON only | planned |
| Version of each device | done | shown when it differs | planned |
| Search and pinned devices | planned, useful from about ten devices | | planned |
| Notice when a device needs an update | planned | | planned |
| Notification when a chosen device goes offline | planned | | planned |
| Network check: IPv4, IPv6, kind of router, and what to change | planned | planned | planned |
| Report for asking for help, without private addresses | planned | planned | planned |

## Using it every day

| Feature | State |
|---|---|
| Shortcuts to web pages on a device | done on Android |
| Switch in the quick settings | done on Android |
| Copy and share an address | done on Android |
| Names instead of addresses, such as `http://homelab.mesh:3010` | next. Needs a small DNS server in the engine, used for `.mesh` only |
| Shortcuts found automatically: the hub looks for web pages on itself | planned |
| Sending files between devices, also from the share menu | planned |
| Rename a device | planned |
| Home screen widget, and turning on by itself away from home | planned |
| Wake a sleeping computer (Wake on LAN) through the hub | planned |

## More networks

| Feature | State |
|---|---|
| Reach other things at home, such as a printer or a router, through one device | planned |
| Send all internet traffic through home, for hotel Wi-Fi | planned |
| Choose which Android apps use the mesh | planned |
| A second hub that takes over | idea, large |

## Managing and safety

| Feature | State |
|---|---|
| Add a device by QR code | done |
| Remove a device | done on the command line |
| Add, rename and remove devices from the phone, if the hub allows that phone | planned |
| Allow or block incoming connections on a computer | done on the command line for firewalld |
| Which device may reach which port | planned |
| Limit a guest to one service and a number of days | idea |
| Signed packages and updates | planned before a first public release |
| Independent security review | needed before recommending it to others |

## Desktop app for Linux and Windows

One app for both systems. It only talks to the service over its local socket, so the connection does not depend on the window.

1. **First start.** Two large choices: "This computer is always on, make it the meeting point" and "Join with a code". Each checks what it needs and says in plain words what is missing, such as a rule in the router.
2. **Main window.** The same list and device page as on the phone.
3. **Add a device.** Shows the QR code and the time it has left, and says when the device has joined.
4. **Tray icon.** State, on and off, copy an address, open a shortcut.
5. **Settings.** Start with the computer, incoming connections, port, provider's port range. An "Advanced" page has everything the command line has.

The service lets everybody read the status but only root change things. An app without a terminal needs a password window (polkit on Linux, a service right on Windows), or the installer names one user who may manage it.

### Which toolkit

| | For | Against |
|---|---|---|
| **Compose Multiplatform** | Shares screens with the Android app, so most features are built once. Makes installers for both systems | Brings its own Java, so it is the largest download |
| Go with a web view (Wails) | One language with the engine, small | All screens a second time, in HTML. Depends on the web view of the system |
| GTK, WinUI | Looks most native | Two more apps to write and maintain |

Suggested: Compose Multiplatform.
