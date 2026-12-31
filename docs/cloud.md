# Cloud side of a product

**Status:** deployed and deleted once on real AWS, in `us-east-1`, on 2026-12-30. A box registered, worked, was updated
and was revoked, and could reach nothing outside its own site. The linter also passes for `us-east-2` and
`us-west-1`.

| File | Once per | Creates |
| --- | --- | --- |
| `deploy/aws/shared.yml` | Product and AWS account | Box type, release bucket, signing key |
| `deploy/aws/stage.yml` | Stage | Permissions, registration, message rules, lost-message queue, alarms, server policy |
| `deploy/aws/example.yml` | Test stage | The two functions below, as small as possible, to try a stage without a server |
| `deploy/aws/create-claim.sh` | Stage | The certificate new boxes use to register |

Each product uses its own id and, better, its own AWS account. Nothing is shared between products.

## What the product's server provides

1. **A registration function.** AWS calls it with the box's `SerialNumber` and waits five seconds. It answers
   `{ "allowProvisioning": true }` only for a serial the office registered and that never registered before.
   When in doubt, or if the database does not answer, it must refuse. The box tries again by itself.
2. **An ingest function.** It receives every message, with its topic in `ingestTopic`. The same message can
   arrive twice. It must ignore an adapter the site does not have, and a response whose site is not the one
   it asked. Give it an on-failure destination, so a database outage loses nothing.
3. **The `siteId` attribute** on the box's AWS thing, set when it is assigned and removed when it is not. It
   is what limits a box to its own site.

The messages are in `contract/schema`, with one example of each in `contract/examples`. Test the server
against both.

## Deploying a stage

These commands create real AWS resources. In this order:

```
aws cloudformation deploy --stack-name acme-box-shared --template-file deploy/aws/shared.yml \
  --parameter-overrides ProductId=acme
aws cloudformation deploy --stack-name acme-box-dev --template-file deploy/aws/stage.yml --capabilities CAPABILITY_IAM \
  --parameter-overrides ProductId=acme Stage=dev RegistrationFunctionArn=… IngestFunctionArn=…
aws iot update-event-configurations \
  --event-configurations '{"JOB":{"Enabled":true},"JOB_EXECUTION":{"Enabled":true}}'
deploy/aws/create-claim.sh acme dev
```

The third command changes the whole account. AWS sends nothing about commands and updates until it runs.

Then attach the stack's `ServerPolicyArn` to the server's role, and give the server the
`ReleaseDownloadRoleArn` for updates.

Deleting the shared stack keeps the release bucket and the signing key on purpose: without that key, no box
in the field accepts another update.

## Good to know

- AWS reads what a box may do only when its connection opens. After changing `siteId` or revoking a certificate, call
  `DeleteConnection` with the box's name: it comes back in seconds with its new permissions, or not at all. Without it a
  newly assigned box needs about a minute, and a revoked one was still connected two minutes later.
- Until that new connection opens, a request to the box is lost. The server should not send any.
- AWS refuses to revoke a certificate twice. A box registered again has its old, revoked certificate next to the new
  one: go on to the next instead of stopping.
- When a site loses internet, AWS notices after about 30 seconds.
- AWS takes at most 8 topics in one subscription and 10 details in the result of a command, and refuses a command
  marked `REJECTED` once it has started. The box respects the three.

## Deleting a test stage

Delete the stacks in reverse order. What is kept on purpose has to be removed by hand: the release bucket with
every version of its files, the signing key (AWS waits at least 7 days), and the box type (deprecate it, wait five
minutes, delete it). The boxes, their certificates, the jobs and the stored registration certificate are not part of
any stack.

## Cost

At AWS's published example prices, US$0.08 per million connected minutes and US$1 per million messages of up to
5 KB, a box that is always on and reports every minute costs about **5 cents a month**, plus about four
messages per ticket. Rules, storage, functions and taxes are extra, and prices change by region. Source:
[AWS IoT Core pricing](https://aws.amazon.com/iot-core/pricing/), read 2026-12-30.
