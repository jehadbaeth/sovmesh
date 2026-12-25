# homemesh

Connects your own computers and phones into one private, encrypted network. No account, no rented server, nobody in between.

One device at home that is always on is the **hub**. The others find it from anywhere, then connect directly to each other when the networks between them allow it. If they do not, traffic goes through your hub.

> **Early version.** It works on Linux. Android works and is being tested, Windows compiles but is not tested on a real machine yet. Nobody has reviewed the security. The encryption itself is WireGuard.

## Linux

```
go build ./cmd/mesh
sudo ./mesh install
```

### With a window

```
desktop/build.sh && desktop/install.sh
```

Then open homemesh from the application menu. It sets up everything and needs no terminal. Building needs Go and a JDK 17 or newer.

### In a terminal

On the computer that is always on:

```
sudo mesh init -block FIRST-LAST
sudo mesh add laptop
```

`add` prints a code that works once, for 15 minutes. On the laptop:

```
sudo mesh join CODE
mesh status
```

- `mesh install -show` lists what the installer would do, without doing it.
- `mesh install -allow-incoming` lets your other devices reach the services of this computer. It changes firewalld.
- `mesh remove NAME` shuts a device out. `mesh uninstall -purge` removes everything.
- `mesh ping NAME` measures the way to a device and tells whether it is direct.
- Every device has a name: `http://laptop.mesh`. On Linux these names are kept in `/etc/hosts`, `mesh install -names=false` leaves that file alone. Type `http://` in the browser, or it searches the web for the name.
- Add devices from your phone or laptop too: allow it once on the hub with `sudo mesh admin phone laptop`, then choose “Add a device” in the app. `-remove` takes the right back.
- `mesh rename hub homelab` gives the hub, or any device, another name.
- `mesh help` and `mesh COMMAND -h` explain the rest.

## What the hub needs

- The devices must be able to reach it. IPv6 needs a rule in the router for UDP port 51900 to the hub. IPv4 works behind provider NAT if the router lets answers from any address in.
- `-block` is the range of external ports your provider gives your home, for example `42100-42225`. It lets devices find the hub again after its port has changed. It is optional.

If the hub does not know its public IPv4 address, for example at the very first start, it asks `stun.cloudflare.com` once. This is the only contact with somebody else's server.

## Licence

MIT, see [LICENSE](LICENSE). It builds on [wireguard-go](https://git.zx2c4.com/wireguard-go) (MIT) and [gVisor](https://gvisor.dev) (Apache 2.0).
