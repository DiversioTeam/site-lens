# Security and supported versions

## Report a concern privately

Use **Security → Advisories → Report a vulnerability** in the repository
if enabled. [GitHub describes the confidential reporting process](https://docs.github.com/en/code-security/security-advisories/guidance-on-reporting-and-writing-information-about-vulnerabilities/privately-reporting-a-security-vulnerability).
If the control is missing, request a private contact from a maintainer
without disclosing the underlying issue. Never put sensitive details in a
public issue, pull request, workflow log or report attachment.

Include the version and operating system, the observed impact, the affected
command, and a minimal synthetic reproduction where safe. Omit credentials,
customer data, raw databases, request headers and private URLs. Maintainers
should acknowledge the report privately, agree on a disclosure timeline,
work on a fix in a restricted workspace and publish an advisory with the
affected and corrected versions when ready. Confirm the reporting channel
works before making the project public.

## Coverage during the preview

| Version | Support | Verification |
|---|---|---|
| Current development branch | Fixes land here first | Local gates and the public workflow |
| Current 0.x preview line | Best effort on the newest patch | Verify release identity, archive and executable version |
| Earlier 0.x patches and forks | No separate backport commitment | Upgrade on a backup copy of the database |

The binary release matrix targets Linux and macOS on amd64 and arm64.
Other operating systems and CPU types are unverified. Build the development
tree with the patched Go toolchain declared in `go.mod`. Review the table
when maintainers approve the first public version.

## Operate safely

- Crawl only authorized sites. Keep the default scope and robots policy.
  Treat a local preview seed as permission for that exact loopback origin.
- Run as an unprivileged user. Keep credentials out of URLs, arguments
  and fixtures. Treat site content, imported data and local reports as
  sensitive and untrusted. Review exports before sharing them.
- Verify the expected release, publisher identity and checksums before
  installation. Archive a known-good binary and a consistent database
  backup before upgrading. The source checkout includes the full rollback
  procedure in `docs/runbooks/release.md`.
