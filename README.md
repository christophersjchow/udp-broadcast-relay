# UDP Broadcast Relay

This relay forwards selected IPv4 UDP broadcast and multicast discovery traffic
between host network interfaces, including VLAN interfaces. Compared with the
original C-based [udp-broadcast-relay-redux](https://github.com/udp-redux/udp-broadcast-relay-redux),
this Go reimplementation monitors interface link and IPv4 address changes and
refreshes its sockets so it can recover after network changes. It only relays UDP
discovery packets; normal application traffic remains between the original
devices.

The relay monitors its configured interfaces and refreshes its sockets when a
link or IPv4 address changes, so it can recover after host network changes.

## Docker Compose

Use host networking so the container can access the host's physical and VLAN
interfaces:

```yaml
services:
  udp-broadcast-relay:
    image: ghcr.io/christophersjchow/udp-broadcast-relay:0.3.0
    container_name: udp-broadcast-relay
    restart: unless-stopped
    network_mode: host
    cap_add:
      - NET_ADMIN
      - NET_RAW
    environment:
      RELAY_ID: "1"
      BROADCAST_PORTS: "30050,32410,32412,32413,32414"
      INTERFACES: "eth0,eth0.100"
      DEBUG: "false"
```

Set `INTERFACES` to the host interface names between which packets should be
relayed. Separate multiple names with commas. `RELAY_ID` must be between 1 and
99; use a unique value on each relay only if legacy TTL detection is enabled.
Set `BROADCAST_PORTS` to a comma-separated list of UDP ports; the relay opens
one receiver for each port. `BROADCAST_PORT` remains available for single-port
configurations, and the command-line `--port` option can be repeated. Set
`DEBUG` to `true` to include packet-level details in the logs.

Optional `MULTICAST_GROUP`, `SPOOF_SOURCE`, and `TARGET_OVERRIDE` settings
are available for networks that need custom multicast or packet addressing.

## Host VLAN setup

Create VLAN interfaces on the Linux host before starting the container. Docker
host networking does not create VLAN interfaces. The switch port connected to
the host must carry the required tagged VLANs.

For a temporary VLAN 100 example, replace `eth0` and the example address with
the interface and reserved address for your network:

```sh
sudo ip link add link eth0 name eth0.100 type vlan id 100
sudo ip address add 192.0.2.2/24 dev eth0.100
sudo ip link set dev eth0.100 up
ip -d link show dev eth0.100
ip -4 address show dev eth0.100
```

Configure the VLAN and its address in the network manager used by the host so
the interface returns at boot. For systemd-networkd, create
`/etc/systemd/network/20-eth0.100.netdev`:

```ini
[NetDev]
Name=eth0.100
Kind=vlan

[VLAN]
Id=100
```

Add the VLAN to the existing `.network` file that manages `eth0`:

```ini
[Network]
VLAN=eth0.100
```

Then create `/etc/systemd/network/30-eth0.100.network`:

```ini
[Match]
Name=eth0.100

[Network]
Address=192.0.2.2/24
```

Merge `VLAN=eth0.100` into the file already used for `eth0`; systemd-networkd
applies the first matching `.network` file. Keep the physical interface and
VLAN under the same network manager. Reserve the host address and allow the
configured UDP port through any host firewall.

## Logs and troubleshooting

The relay writes structured JSON logs to stdout. Read them with
`docker logs udp-broadcast-relay` or the container manager's log viewer. Set
`DEBUG=true` temporarily when packet-level details are needed.

Check that each configured interface exists, is up, and has an IPv4 address:

```sh
ip -d link show
ip -4 address show
```

The logs include interface indexes and addresses. After a link or address
change, look for the updated interface state and the `relay ready` message.
Loop prevention tracks the last 4,096 forwarded UDP payloads and their
destination ports for two seconds. The window can be changed with
`LOOP_DETECTION_WINDOW` (for example, `5s`) or `--loop-window`. Packet source
and destination addresses, source port, DSCP/ECN, and TTL are not part of the
tracking key, so address or QoS rewrites do not change a match. The incoming
DSCP/ECN value is preserved when forwarding.

When the tracking cache is full, new packets are dropped with a warning until
entries expire. Identical legitimate payloads sent to the same UDP port within
the window may also be suppressed. Tracking cannot prevent loops if a returning
packet arrives after the window or its payload changes. All participating
relays must be upgraded together; this tracking method is not interoperable
with the previous DS-field marker. Exact legacy TTL detection is disabled by
default because it can mistake ordinary packets for relay echoes. Enable the
ambiguous fallback only when needed with `LEGACY_TTL_DETECTION=true` or
`--legacy-ttl-detection`; it does not support router-decremented TTLs.
Recognizable packets using the previous DS-field marker take precedence over
the fallback.
Packets whose IPv4 size exceeds an egress interface's MTU are dropped with a
warning; reduce discovery packet size or configure a suitable MTU if this occurs.

## License

GPL-2.0. See [LICENSE](LICENSE).
