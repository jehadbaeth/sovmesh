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

**A television** has no camera and no good keyboard, so it is the other way round. It shows a code with a fresh public key and its address in the home network. The phone scans it, encrypts the invitation for that key (HPKE with X25519 and ChaCha20-Poly1305), and sends it there through the home network. Who listens in the Wi-Fi or has photographed the screen cannot read it. The television proves with its answer that it has the right key. After one invitation it stops listening.

## How devices find each other

At home this is easy: devices in the same network can just call each other. Outside there are two obstacles.

- **Addresses change.** A phone gets a new one whenever it changes its network.
- **Routers let nobody in.** They only let answers in to what somebody inside has sent out before. Phone networks and many providers put one more such router in front of whole streets.

sovmesh uses exactly this rule: if both sides send at the same moment, each router takes the packets of the other side for an answer. Everything below serves to get both sides to do that, to the right address, at the right time.

### Step 1: the hub learns its own address

Behind a router a computer does not see how it looks from outside. Usually a public server tells it. The hub can mostly do without:

```mermaid
sequenceDiagram
    participant H as Hub
    participant P as The provider's network
    Note over H: Two extra ports, A and B, and the port of the tunnel
    H->>P: A asks B, at its outer address
    P->>H: B sees: this came from 203.0.113.7, port 42101
    H->>P: B asks A, at its outer address
    P->>H: A sees: this came from 203.0.113.7, port 42102
    H->>P: The tunnel asks A
    P->>H: A sees: the tunnel is at 203.0.113.7, port 42117
    Note over H: Asked again all the time, so the ports stay open and a change is noticed
```

To begin this, the hub has to know one outer address. If you have told it the port range of your provider, it searches there. Otherwise it asks a public server, `stun.cloudflare.com` unless you choose another one or forbid it. That happens at every start, and again when A and B lose sight of each other. Behind some routers, which do not let a home call itself, they never see each other. The hub then asks less and less often, down to once in 15 minutes.

With IPv6 none of this is needed, because the hub has a real address of its own.

### Step 2: a device calls the hub

The QR code holds the hub's addresses: the one at home, IPv6, and the public IPv4. A device calls **all of them at once**, and the first answer wins. At home that is the short way through the living room, elsewhere another one.

After that the device keeps one question open at the hub. The hub answers as soon as there is news. So both know at any moment where the other is, and the device learns how it looks from outside: the hub simply tells it where the question came from.

If the hub's port has changed in the meantime, the device tries the addresses it knows, and then, slowly, the port range of the provider.

### Step 3: the dance

The phone wants to reach the laptop. Both are connected to the hub, so the hub knows all their addresses: in their own network, IPv6, and public IPv4.

```mermaid
sequenceDiagram
    participant A as Phone
    participant RA as Its router
    participant H as Hub
    participant RB as The other router
    participant B as Laptop
    H-->>A: Dance with the laptop in 2.5 seconds. Its addresses, and a secret word
    H-->>B: Dance with the phone in 2.5 seconds. Its addresses, and the same word
    Note over A,B: 3 seconds of opening doors
    A->>RA: Short packets to the laptop
    Note over RA: Door open, the packet dies on the way
    B->>RB: Short packets to the phone
    Note over RB: Door open, the packet dies on the way
    Note over A,B: Now for real
    A->>B: WireGuard handshake, to all addresses
    B->>A: Answer, to where it came from
    Note over A,B: Two pings answered: this way is used
```

The details make the difference:

- **At the same moment.** The hub gives the order 2.5 seconds ahead, so that it has reached both.
- **Short packets first.** They live for 4 hops. That is enough to pass the own router and open the door, but not enough to arrive. Some routers treat a packet that nobody has asked for as an attack, and give the sender another port. Then the address that the hub has told would be wrong.
- **All ways together.** The local network and IPv6 need no doors, so they are tried from the first moment. IPv4 joins after the 3 seconds.
- **Only one leads.** If both start a WireGuard handshake at once, the two cancel each other. So the device with the lower number starts, and the other one only opens its door.
- **The secret word.** Behind two routers in a row, a packet can come from an address that nobody knew. If it carries the word of this dance, it is genuine, and the answer goes there.
- **It must work both ways.** A way counts only after two pings have come back.

This takes from half a second, in the same network or over IPv6, to about 4 seconds. After 9 seconds without success the devices give up for now and go on through the hub. They try again after 2 seconds, then 5, 10, 30, up to 5 minutes. A new network or a new address starts from the beginning.

### Step 4: staying together

- Both sides check the direct way all the time while it is used. If answers stay away for about 1.5 seconds, the traffic goes through the hub at once, and a new dance begins. Open connections survive that.
- A computer with a cable and Wi-Fi compares both, and moves to the better one when packets get lost.
- After two minutes without traffic the direct way goes to sleep, which saves the battery. The first packet goes through the hub and wakes it.

### What can go wrong

Some networks give every connection another outer port, so the address that the hub knows is useless to others. Mostly these are company networks and some mobile providers. If only one side is like that, IPv6 often helps. If both are, the traffic stays on the way through your hub. The app shows for each device which way is in use, and `mesh check` says what stands in the way.

Whoever listens in between, or passes packets on, gains nothing from any of this. The dance only finds a way. Who is at the other end is proven by the WireGuard keys, which the devices got from your hub.

## Names

The hub hands out the list of names.

- **On Linux** a small helper writes them to `/etc/hosts`, in a part of its own. The service itself may not write there.
- **On Windows and macOS** the service writes them to the hosts file in the same way.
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

On Linux the device does two things. Rules next to the routing table lead everything into the mesh. And a table of its own in nftables, `sovmesh`, refuses what would leave by any other way, except for the network around you. Questions for names are redirected to a small name server on the computer itself, which asks at home. So it does not matter which program asks, or whom.

The table is the last thing to go and the first to come. A small service closes the door before the network comes up, a crash leaves it closed, and an update hands it over from the old version to the new one. Switching the internet through home off, a normal stop and uninstalling remove it. If another program removes it, it is there again within seconds.

If you are at home, the device notices it and uses the network directly. The addresses alone do not prove that, because any Wi-Fi can use the same ones and even pass your packets on to your home. So the device also measures: an encrypted answer of the hub has to be back within 3 milliseconds. The way from a café to your home takes longer, and nobody can make it shorter. If the measurement fails at home, nothing breaks, the traffic then goes through the hub.

## Files

Files use one port of the mesh address in a small network stack inside the service. So they need no firewall rule. The receiver keeps them until the app or `mesh get` takes them, because the service may not write into your folders. The sender first asks how much is there already, and goes on from that point.

## Services

Every computer knocks on its own open ports and notes which of them answer with a web page. The hub does it once a minute, the others every five minutes and when a port opens or closes. Pages that only listen on the computer itself (`127.0.0.1`) are left alone. Phones and televisions do not look at all.

A computer tells the hub what it has found. A firewall there may still keep everybody out, so the hub knocks on each page itself before it tells the others. If it does not get through, the page appears only on its own computer, with the reason.

The title of a page is its name, and it has a picture. Only the computer with the page opens that picture, up to a size limit, and draws it anew as a small PNG. A device that shows it draws it once more. So the apps never open a file that some program has made. Pictures in the SVG format are left out, such a page gets a coloured letter. A limited device hears only of the pages that it may open, and nobody hears of the pages on a limited device.

To leave a computer out, switch off “Show the web pages of this computer” in its settings, or run `mesh services off` there.

Favourites, other names and their order stay on each device.

## Battery

A phone that is not being used asks the hub one question, and the hub keeps it open until there is news. After two minutes without traffic, direct connections go to sleep. The first packet wakes them.

## In the code

[AGENTS.md](../AGENTS.md) maps these parts to files.
