# Contributing

Thank you for your interest. Real-world reports help the most right now: which printer or box you tried, and
what happened.

## Before a change

For anything larger than a fix, open an issue first. Two questions decide most of them:

- Does it keep the [rules](docs/architecture.md#rules)? They are not negotiable.
- Is it for the core, or is it your own adapter? An adapter can live in your repository.

## Making it

```sh
go vet ./... && go test -race ./...
```

Some tests run only on Linux. On another system, use a container:

```sh
git archive HEAD | docker run --rm -i golang:1.26 sh -c 'mkdir /src && tar x -C /src && cd /src && go test -race ./...'
```

- One job per package and per file. Dependencies point down; a test checks it.
- Any new behavior has a test. If it is about safety, break the code on purpose and see the test fail.
- A change to a message changes `docs/contract.md`, its schema and its example together.
- Comments explain why, not what.
- Never put real addresses, serials, certificates or customer names in code, tests or issues.
