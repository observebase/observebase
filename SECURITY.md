# Security policy

## Report a vulnerability

Report a vulnerability privately through GitHub: open the repository's **Security** tab and choose **Report a vulnerability**, or go to https://github.com/observebase/observebase/security/advisories/new.
Do not open a public issue or pull request for it.

Include what you found, the version or commit, the steps to reproduce it, and what an attacker gains.
A proof of concept helps.
Do not include real credentials or data from a system you do not own.

## What to expect

One maintainer reads the reports, so these are targets and not guarantees:

- A first reply within 7 days.
- After that, an update at least every 14 days until the report is closed.
- A fix in a new release, with an advisory that credits you unless you ask us not to.

The report stays private between you and the maintainer until the advisory is out.
Please keep the details private until then too.
If you have no reply after 14 days, open a public issue that says only that a security report is waiting, with no details of it.
There is no bug bounty.

## Supported versions

Only the latest release receives security fixes, starting with 0.1.0.
A fix ships as a new release and is not carried back to older ones, so upgrade to get it.

## Scope

In scope are the server, the `observebase` CLI and its installer, the web app, the container image, the Helm chart, the Compose files and the Enterprise code under `ee/`.
[Security model](https://docs.observebase.com/operate/security-model/) describes what the server protects.

Out of scope:

- The demo stack's fixed logins, Postgres password and OIDC client secret.
  They are development values, and the demo binds to 127.0.0.1 for that reason.
  Running the demo on a network-reachable host is a misconfiguration, not a vulnerability.
- Findings that need an Admin to attack their own deployment, such as an Admin allowing a malicious domain on the outbound allowlist.
- Vulnerabilities in a dependency with no path to exploit them through Observebase; report those upstream.
