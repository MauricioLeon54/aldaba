# Architecture

## The idea

A product's program is a **profile** (who it is), its **adapters** (what it can do) and a call to `Main`. The
core knows nothing about any product or device. A product contains only the adapters it lists, so code it
does not use is not on the box at all.

## Rules

1. **Outgoing only.** Nothing listens on the customer's network.
2. **No generic proxy.** A message names an operation from a list compiled into the program. It can never carry
   the address of a device. The one link a message may carry, to download a large ticket, must be on the host
   the configuration names.
3. **No remote command line.** Every remote action is a named operation.
4. **Never repeat by itself.** The box runs each request once. Only the server knows if repeating is safe.
5. **Say what is known.** A result that may or may not have happened is reported as uncertain.
6. **Nothing shared between products.** Each has its own names, certificates, signing key and cloud resources.
7. **Secrets stay in memory.** Device passwords never touch a file, a log or a report.

## Layers

Dependencies point down only. [`internal/architecture_test.go`](../internal/architecture_test.go) fails if a
package imports something it should not.

```mermaid
flowchart TD
  main["aldaba<br/>the entry point"] --> agent
  agent["internal/agent<br/>joins everything"] --> parts
  parts["internal/…<br/>one job each"] --> public
  adapters["adapters/printer, adapters/camera, adapters/httprelay"] --> public
  public["adapter, profile<br/>what products use"]
```

- `adapter` and `profile` import nothing else from here. They are the public promise.
- An adapter sees only `adapter`. It cannot reach the connection, the configuration or another adapter.
- Only `internal/agent` knows all the parts. The parts do not know it.

| Package | One job |
| --- | --- |
| `agent` | Joins the connection, configuration, adapters, commands and health |
| `broker` | The one MQTT connection |
| `registration` | The box's own certificate, the first time |
| `shadow`, `site` | The configuration received, and the one in use |
| `request` | Run one operation and report how it ended |
| `credentials` | Device passwords, on demand and in memory |
| `job`, `release` | Commands, and signed updates |
| `telemetry`, `host`, `statuslight` | Health report, the box's own state, and the light |
| `lan`, `command`, `login` | Changes to the box itself |
| `breakglass`, `tunnel` | Emergency shell |
| `fakecloud`, `testkit` | Tests only |

## The life of a request

1. It arrives on the topic of one adapter at one site. A box that has moved ignores its old site.
2. A repeated id is dropped. MQTT may deliver a message twice.
3. An operation that is not on the list is rejected before the adapter sees it.
4. The adapter runs it once, within a time limit.
5. The answer says what happened. What that means for the business is the server's decision.

## The life of a configuration

The server writes one document. The box checks all of it before touching anything, and applies it whole or not
at all. An adapter whose settings did not change keeps running with whatever it has queued. If the box's
network address changes and no device answers within a minute, the old address returns.

## Choices

| Choice | Why |
| --- | --- |
| Go | One file with no dependencies, easy to copy, run and replace |
| A library, not a program with a settings file | What a box can do is fixed when it is built and signed |
| AWS IoT Core | Certificates per box, stored configuration, tracked commands and tunnels, with no server to run |
| OpenWrt | Small, runs on cheap routers, and can be stripped of everything a box does not need |
| Results as events | A job can wait longer than any request should |
