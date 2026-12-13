# Security policy

## Report a vulnerability

Use [GitHub’s private reporting form][report]. Include the affected commit,
the observed behavior, the potential impact and a minimal reproduction
with synthetic data. Keep security details out of public issues and pull
requests.

Remove credentials, signed URLs, personal information and production logs
from examples before submitting a report.

## Deployment boundaries

The API serves plain HTTP without authentication. Terminate TLS and apply
access controls and request limits at the ingress. Restrict outbound traffic
to the trusted HTTPS feed configured by the operator.

Keep `.env` files and raw case records out of Git. See the
[configuration guide](README.md#configuration) for URL and environment
variable handling.

[report]: https://github.com/thirathawat/covid-summary-api/security/advisories/new
