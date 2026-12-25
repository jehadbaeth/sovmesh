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

Many providers share one IPv4 address between homes, and the port that the hub has outside can change at any time. The hub opens two more ports and lets them ask each other, through the provider's network, what they look like from outside. This also keeps the ports open. No outside server is needed as long as the hub knows its address from before.

Only without that knowledge it asks a public server once. You can choose which one, or forbid it. Then the hub is reachable over IPv6 only, unless it already knows its IPv4 address.

## Names

The hub hands out the list of names.

- **On Linux** a small helper writes them to `/etc/hosts`, in a part of its own. The service itself may not write there.
- **On Windows** the service writes them to the hosts file in the same way.
- **On Android** the app answers questions for names that end in `.mesh` and passes all others on to the servers the phone uses anyway.

## Battery

A phone that is not being used asks the hub one question, and the hub keeps it open until there is news. After two minutes without traffic, direct connections go to sleep. The first packet wakes them.

## In the code

[AGENTS.md](../AGENTS.md) maps these parts to files.
