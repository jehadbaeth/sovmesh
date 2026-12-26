# How sovmesh works

## The parts

- **The hub** is one computer of yours that is always on. It knows the devices, tells them where the others are, and passes traffic on when there is no direct way.
- **Devices** are all the others. Each has its own key that never leaves it.
- **The service** runs in the background on each computer and does the work. The app and the command `mesh` only talk to it, so the connection does not depend on a window.

Every device gets an address such as `10.77.0.2` that stays the same everywhere. The hub is always `10.77.0.1`.

## A device joins

```mermaid
sequenceDiagram
    participant You
    participant Hub
    participant New as New device
    You->>Hub: Add "phone"
    Hub-->>You: QR code, works once, 15 minutes
    You->>New: Scan it
    New->>Hub: Encrypted with the key from the code: here is my own key
    Hub-->>New: Welcome
    Note over Hub,New: The key from the code is worthless now
```

The code holds the addresses of the hub, its public key and a secret. So the new device knows that it talks to the right hub, and the hub knows that the device was invited. The private key of the device is made on the device and is never sent.

## Two devices find each other

Most routers let nobody in from outside. But they let answers in to what a device has sent itself. sovmesh uses that:

```mermaid
sequenceDiagram
    participant A as Phone
    participant H as Hub
    participant B as Laptop
    A->>H: I am here, at these addresses
    B->>H: I am here, at these addresses
    H-->>A: Call the laptop in 2.5 seconds
    H-->>B: Call the phone in 2.5 seconds
    A--xB: Short packets, only to open the own router
    B--xA: Short packets, only to open the own router
    A->>B: Now for real, to all known addresses
    B->>A: Now for real, to all known addresses
    Note over A,B: The first way that works is used
```

The short packets live just long enough to pass the own router. If they reached the other router first, some would treat them as an attack and change the port.

IPv6, the local network and IPv4 are all tried at once. If a try fails, traffic keeps going through the hub, and the devices try again later with growing pauses. When a device changes its network, for example from Wi-Fi to mobile data, it starts over.

## The hub finds itself

Many providers share one IPv4 address between homes, and the port that the hub has outside can change at any time. The hub opens two more ports and lets them ask each other, through the provider's network, what they look like from outside. This also keeps the ports open.

At the start, and when the ports lose sight of each other, the hub asks a public server for its address. Behind some routers that is every few seconds. You can choose which one, or forbid it. Then the hub is reachable over IPv6 only, unless it already knows its IPv4 address.

## Names

The hub hands out the list of names.

- **On Linux** a small helper writes them to `/etc/hosts`, in a part of its own. The service itself may not write there.
- **On Windows** the service writes them to the hosts file in the same way.
- **On Android** the app answers questions for names that end in `.mesh` and passes all others on to the servers the phone uses anyway.

## Protection from quantum computers

WireGuard's own key exchange could be broken by a large quantum computer, if one is ever built. Somebody could record traffic today and read it then. So each device and the hub also exchange a secret with ML-KEM-768, a method made to withstand that. The secret goes into the handshake of WireGuard as its "preshared key", as WireGuard's authors intend it. It is renewed every hour. For a direct connection the hub makes a secret for the two devices and gives it to both.

If one side does not know the newest secret, for example after a crash, both try the one before. A device that has never had a secret, because its version is old, still connects as before, and the app shows the difference.

### The exact methods

| | |
| --- | --- |
| Protocol | WireGuard, `Noise_IKpsk2_25519_ChaChaPoly_BLAKE2s` |
| Data | ChaCha20-Poly1305, 256 bit keys |
| Key exchange | X25519, new keys about every 2 minutes while there is traffic |
| Hash and key derivation | BLAKE2s with HKDF |
| Against quantum computers | ML-KEM-768 (FIPS 203), HKDF-SHA-256, a 256 bit secret as preshared key, renewed about every hour |
| Secret for a direct connection | 256 random bits from the hub, sealed for each device with AES-256-GCM |

The app shows them for each device under "Encryption", with the time of the last handshake and the public keys. On the command line it is `mesh status -crypto`.

## Limits for a device

The hub keeps the rules. The device that receives a packet enforces them, because direct packets never pass the hub. It remembers who has started a connection, so answers get through. A device that is too old for this gets no direct connection to a limited one, and the hub does it instead.

## Internet and home network

Traffic for the outside goes to the hub inside the mesh. There a small network stack inside the service ends each connection and opens a new one, as a program on the hub would. So the hub needs no special rights, no forwarding in the system and no firewall rules. The hub refuses its own addresses and anything that is not meant to be reached.

On Linux the device sets rules of its own next to the routing table. A normal stop removes them. After a crash they stay and keep traffic from going past home, until the service is back two seconds later. While the internet goes through home, IPv6 is answered with "no route", because it would go past home, and all questions for names go to the hub.

If you are at home, the device notices it and uses the network directly.

## Files

Files use one port of the mesh address in a small network stack inside the service. So they need no firewall rule. The receiver keeps them until the app or `mesh get` takes them, because the service may not write into your folders. The sender first asks how much is there already, and goes on from that point.

## Battery

A phone that is not being used asks the hub one question, and the hub keeps it open until there is news. After two minutes without traffic, direct connections go to sleep. The first packet wakes them.

## In the code

[AGENTS.md](../AGENTS.md) maps these parts to files.
