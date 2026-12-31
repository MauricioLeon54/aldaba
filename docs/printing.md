# Printing

The `printer` adapter (`adapters/printer`) sends finished bytes, ESC/POS or ZPL, to printers on the site's network.
It never draws a ticket.

**Status:** tested with simulated printers on Linux and macOS. Not yet with a real printer or a real box. Finding
printers and reading their status were tried on OpenWrt with simulated ones, following the makers' documentation.

## Settings

```json
{ "printers": [{ "id": "kitchen", "host": "192.168.1.50", "port": 9100 }], "downloadHost": "bucket.s3.us-east-2.amazonaws.com" }
```

`language` is optional: see [paper and cover](#paper-and-cover). Up to 32 printers. `host` must be a private IP address. `port` is 9100 when left out. Without `downloadHost`,
only jobs carried in the message are accepted. Give each printer a fixed address in the site's router.

## Finding the printers

Operation `discover`, with no body. The box looks at its own networks and answers what has port 9100 open:

```json
{ "printers": [{ "host": "192.168.1.50", "port": 9100, "mac": "00:26:ab:00:00:01", "printerId": "kitchen" }] }
```

- `printerId` is there when it is already configured. That one is not touched, because it may be printing.
- `mac` helps to give the printer a fixed address in the router.
- It takes a few seconds, prints nothing, and looks at 254 addresses per network at most.
- An empty list of `printers` in the settings is valid, to discover before configuring any.

It finds devices, not their names. To know which is which, send a short test ticket to each.

## Paper and cover

With `"language": "escpos"` (receipts) or `"language": "zpl"` (labels) in a printer's settings, the health report says
what is wrong with it, in `status`:

| `status` | Meaning |
| --- | --- |
| `OUT_OF_PAPER`, `OUT_OF_RIBBON` | It cannot print |
| `COVER_OPEN`, `PAUSED`, `ERROR` | Somebody has to go to the printer |
| `PAPER_LOW` | It still prints |
| `NO_ANSWER` | It takes connections but does not say how it is. Some Zebra printers do this when they are out of labels |

**Set the language only when you are sure.** A printer that does not speak it prints the question. Without it, the
report says only whether the printer answers.

## Sending a job

Operation `print`. The bytes go in `data` (base64) when the whole message fits in 128 KB, about 90 KB of
ticket. Larger ones, usually with a logo, use a link:

```json
{ "jobId": "uuid", "printerId": "kitchen", "ttlSec": 300, "data": "G0A..." }
{ "jobId": "uuid", "printerId": "kitchen", "ttlSec": 300, "url": "https://...", "sha256": "..." }
```

- `jobId`: at most 50 letters, digits or dashes. The same id never prints twice; sending it again answers its
  current state. To print a copy, use a new id.
- `ttlSec`: how long the job may wait for its printer, 1 second to 1 hour. Use less for a receipt than for a
  kitchen order.
- `url`: https, on `downloadHost` only, at most 2 MB. The box downloads it before accepting the job.

The answer is `{ "jobId": "…", "state": "QUEUED" }`. From then on the job ends in exactly one result, unless
the box dies or is moved to another site. The server should treat a job with no result well past its
`ttlSec` as uncertain.

## Result

Sent as an event with id `job-{jobId}`. It waits for the connection and survives a restart.

```json
{ "jobId": "…", "printerId": "kitchen", "result": "UNCERTAIN", "reason": "the printer stopped accepting data" }
```

| Result | Meaning | Send again? |
| --- | --- | --- |
| `COMPLETED` | The printer received every byte | Not needed |
| `NOT_SENT` | Nothing left the box | Yes, with a new id |
| `EXPIRED` | The printer did not answer in time. Nothing left the box | If it still makes sense |
| `UNCERTAIN` | Something may be on paper | **Only after a person looks** |

`COMPLETED` proves the printer has the data, not that the paper came out. A printer can take a short ticket
and then run out of paper.

## What happens when

| Situation | Outcome |
| --- | --- |
| Printer off or unplugged | The job waits, in order, until `ttlSec` |
| Paper runs out during a long ticket | `UNCERTAIN` after 30 seconds without progress |
| Program restarts or updates | Waiting jobs continue once it connects again. One in progress gets 8 seconds to finish, then `UNCERTAIN` |
| Power cut or box restart | Waiting jobs return `NOT_SENT`. The box cannot know how long it was off |
| Printer added or changed | Other jobs keep their place |
| Printer removed | Its jobs return `NOT_SENT` |
| Box moved to another site | Its jobs and tickets are deleted, without a result |

## Limits

- 100 jobs waiting per printer, 64 MB in total. More are rejected.
- Requests that arrive together may be queued in either order. When order matters, wait for each answer.
- Ticket bytes are deleted from the box as soon as the job ends.
- Printing through the box needs internet. Products keep direct printing as a fallback.

## Checking an unplugged printer

This test drops every packet, so it runs only in a disposable container:

```
tar c --exclude .git . | docker run --rm -i --cap-add NET_ADMIN golang:1.26 sh -c 'mkdir /src && tar x -C /src && cd /src &&
  apt-get update && apt-get install -y iproute2 && ALDABA_NETEM=1 go test -v -run Unplugged ./adapters/printer'
```
