# Security

Aldaba runs inside other people's networks, so security reports come first.

**Please do not open a public issue.** Use
[private reporting](https://github.com/MauricioLeon54/aldaba/security/advisories/new) and include what someone
could do and how to reproduce it.

Only the latest version is supported. This is an early project kept by one person, with no guaranteed response
time.

## What matters most

- Reaching a device, a site or a box that a message should not reach.
- Running anything outside the list of operations.
- Installing a release that the product did not sign.
- Reading device passwords, certificates or ticket contents.
- Printing or repeating an operation without being asked.

## Known and accepted

- Whoever holds the box in their hands can read its files, including its certificate. Revoke a lost box.
- The registration certificate is the same on every new box. It only allows asking to register, and the server
  must accept only serials it knows.
- A box can use any adapter name inside its own site. The server must ignore the ones the site does not have.
- Plain HTTP and raw printing are not encrypted inside the customer's network, because the devices do not
  support it.
