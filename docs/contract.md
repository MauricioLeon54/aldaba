# Contract between a box and its server

The exact names and messages. `contract/schema` has the same messages as JSON Schema. Changing anything here changes every box and every server that uses it, so
change this file first. In the names below, `{product}` is the product's id, such as `acme`.

**Status:** checked on real AWS on 2026-12-30, with the program on OpenWrt in a container.

## 1. Names

| Thing | Value |
| --- | --- |
| Stage | One of the product's own list, such as `dev` or `prod` |
| Serial | Address of the internet port, 12 lowercase hex digits: `0200c0ffee01` |
| Device name and MQTT client id | `{product}-{stage}-box-{serial}`. They must be equal |
| Provisioning template | `{product}-{stage}-box`, with one parameter, `SerialNumber` |
| Client id before registration | `claim-{serial}` |
| Stored configuration | AWS named shadow `config` |

## 2. Topics

| Topic | Direction | Content |
| --- | --- | --- |
| `{product}/{stage}/site/{siteId}/{adapter}/request` | server → box | §3.1 |
| `{product}/{stage}/site/{siteId}/{adapter}/response` | box → server | §3.2 |
| `{product}/{stage}/site/{siteId}/{adapter}/event` | box → server | §3.3 |
| `{product}/{stage}/box/{device}/telemetry` | box → server | §4 |
| `{product}/{stage}/box/{device}/credentials/get` | box → server | §7 |
| `{product}/{stage}/box/{device}/credentials` | server → box | §7, **secret** |
| `$aws/things/{device}/...` | both | shadow (§5), jobs (§6), tunnels (§8) |

All use QoS 1 and none is retained. A message is at most 128 KB; the box refuses to send a larger one.

AWS reads a box's site when its connection opens. A box assigned while connected is refused its new topics,
so it restarts itself after one minute and connects again.

## 3. Messages of an adapter

### 3.1 Request

```json
{ "requestId": "uuid", "operation": "print", "body": {}, "timeoutMs": 8000 }
```

- `requestId`: at most 64 bytes. The box runs each id **once**. MQTT may deliver a message twice, and a copy
  is dropped without an answer. The box remembers the last 256 ids in memory, so not across a restart.
- `operation`: from the adapter's compiled list. Any other is rejected.
- `body`: any JSON. The adapter decides what it accepts.
- `timeoutMs`: optional. 15 seconds by default, 60 at most.

Requests can run at the same time and their order is not guaranteed. An adapter that needs order, such as
a printer, must keep its own queue.

### 3.2 Response

```json
{ "requestId": "…", "outcome": "DELIVERED", "result": {}, "durationMs": 42 }
{ "requestId": "…", "outcome": "CHANNEL_ERROR", "message": "connection refused", "durationMs": 3 }
```

| Outcome | Meaning |
| --- | --- |
| `DELIVERED` | The operation finished. `result` is the adapter's |
| `REJECTED_OPERATION` | Not on the list, or the body is not acceptable. Nothing was attempted |
| `CHANNEL_TIMEOUT` | The time ran out. **It may still have happened** |
| `CHANNEL_ERROR` | It failed. Whether anything happened depends on the operation |

The box never repeats an operation. Only the server knows if repeating is safe.

### 3.3 Event

```json
{ "eventId": "reading-1", "occurredAt": "2026-12-30T18:00:00.000Z", "payload": {} }
```

An event can arrive twice with the same `eventId`; the server keeps one.

## 4. Telemetry

Sent every `telemetryIntervalSec`, 60 by default, and right after connecting or changing configuration.

```json
{
  "schemaVersion": 1, "thingName": "…", "agentVersion": "0.1.0", "imageVersion": "…", "sentAt": "…",
  "uptimeSec": 1234, "loadAvg1": 0.01, "memTotalKb": 1013972, "memAvailableKb": 927556,
  "storageFreeKb": 7130000, "temperatureMilliC": 45504, "wanIp": "…", "lanIp": "…", "configVersion": 3,
  "adapters": [
    { "name": "printer", "checkedAt": "…",
      "devices": [{ "id": "d1", "reachable": true, "latencyMs": 1, "status": "OUT_OF_PAPER" }] }
  ],
  "counters": { "delivered": 12, "failed": 0, "rejected": 1 },
  "lastRequestAt": "…"
}
```

Unknown values are left out. `status` is a short code, never text written by the device: see
[printing](printing.md#paper-and-cover). At most 32 devices
per adapter.

## 5. Configuration

`desired`, written only by the server:

```json
{
  "schemaVersion": 1, "configVersion": 3, "siteId": "uuid", "telemetryIntervalSec": 60, "credentialsVersion": 2,
  "adapters": { "printer": { "host": "192.168.1.100" } },
  "lan": { "mode": "static", "ip": "192.168.1.50", "netmask": "255.255.255.0" }
}
```

- `configVersion` goes up on every change. A version that failed is not tried again; send a new one.
- The document is applied **whole or not at all**. An adapter this version of the box does not have refuses
  all of it, so the server learns that the box needs an update.
- An adapter whose settings did not change keeps running, with anything it has queued.
- The box does not store its configuration. After a restart it does nothing until it connects.
- No `siteId` means unassigned: the box runs nothing.
- `lan` is optional, `static` or `dhcp`. A change is kept only if at least one device answers within 60
  seconds. Otherwise the previous address returns and `applyError` says so.
- AWS limits this document to 8 KB. Lists that can grow, such as printers, must stay small.

`reported`, written only by the box:

```json
{ "appliedConfigVersion": 3, "applyError": null, "agentVersion": "0.1.0", "imageVersion": "…" }
```

## 6. Commands

AWS IoT Jobs with `{ "operation": "…" }`. A command waits while the box is offline. One the box refuses ends as
`FAILED` with `"attempted": "false"`: AWS does not take `REJECTED` once a command has started.

| Operation | Does |
| --- | --- |
| `restartAgent` | Restarts the program |
| `reboot` | Restarts the box |
| `checkDevices` | Checks every device; one detail per adapter |
| `collectDiagnostics` | Network, storage, temperature and the last 20 log lines; at most 8 KB |
| `updateAgent` | `version`, `url`, `sha256`, `signature`: installs a signed release. The box first runs it once to check that it starts and is the right one, and returns to the previous one if it cannot connect within 120 seconds |
| `openBreakGlass`, `closeBreakGlass` | Emergency access (§8) |

The details of a result follow AWS's rules: at most ten, names of letters, digits and `:_-`, and values of one
line. The box adapts them, so a line break in the log arrives as ` | `.

## 7. Device credentials

Used only when `credentialsVersion` is set.

1. The box sends `{ "requestId": "uuid" }`.
2. The server finds the box's **current** site in its own records, never in the message, and answers
   `{ "requestId": "…", "credentialsVersion": 2, "credentials": { "printer": { "username": "…", "password": "…" } } }`,
   or `"credentials": null`. At most 8 KB.
3. The box accepts only the answer to its latest request. It keeps the credentials in memory, never in a
   file or a log, and drops them when it leaves the site.

Without an answer it asks again after 30 seconds, doubling up to every 10 minutes.

## 8. Emergency access

AWS IoT Secure Tunneling. `openBreakGlass` carries `tunnelId`, the operator's `publicKey` and `expiresAt`, at
most 60 minutes ahead. The box also needs the single-use token AWS sends on `tunnels/notify`. The shell
listens only inside the box and closes by itself. The operator uses `cmd/breakglass`.

## 9. First registration

Without its own certificate, the box connects with the shared claim certificate, asks AWS for a new one and
registers with its serial. The server's hook must accept only serials it already knows. Once stored, the
box deletes the claim key. A refusal is retried, up to every 10 minutes.

## Files on the box

`{service}` is `{product}-box`.

| Path | What |
| --- | --- |
| `/usr/bin/{service}` | The program, with `.prev` beside it after an update |
| `/etc/init.d/{service}` | `deploy/openwrt/box.init` |
| `/etc/{service}/box.env` | `ALDABA_STAGE` and `ALDABA_MQTT_URL` |
| `/etc/{service}/*.pem*` | Broker CA, claim certificate, device certificate, release public key |

## Status light

| Light | Meaning | Do |
| --- | --- | --- |
| Solid | Connected, every device answers | Nothing |
| Slow blink | Connected, but a device does not answer or the box has no site | Check the device and the LAN cable |
| Fast blink | No connection | Check the internet cable |
