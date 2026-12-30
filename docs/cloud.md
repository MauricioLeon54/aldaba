# Cloud side of a product

**Status:** the templates pass AWS's linter for `us-east-1`, `us-east-2` and `us-west-1`, and the tests run a
box under their exact permissions. **They have never been deployed.**

| File | Once per | Creates |
| --- | --- | --- |
| `deploy/aws/shared.yml` | Product and AWS account | Box type, release bucket, signing key |
| `deploy/aws/stage.yml` | Stage | Permissions, registration, message rules, lost-message queue, alarms, server policy |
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

## Cost

At AWS's published example prices, US$0.08 per million connected minutes and US$1 per million messages of up to
5 KB, a box that is always on and reports every minute costs about **5 cents a month**, plus about four
messages per ticket. Rules, storage, functions and taxes are extra, and prices change by region. Source:
[AWS IoT Core pricing](https://aws.amazon.com/iot-core/pricing/), read 2026-12-30.
