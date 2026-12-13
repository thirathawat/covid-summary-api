# Contributing to COVID-19 Summary API

Follow the [local setup](README.md#run-locally) to start the service.
Use synthetic cases for examples, tests and bug reports. Report security
issues through the [private reporting process](SECURITY.md).

## Make a change

Start a branch from `main`. Keep each change focused on one behavior.
For a bug fix, add a test that reproduces the problem before changing the
implementation.

Use the [Google Go Style Guide][style] and format Go files with `gofmt`.
Use `httptest` for feed responses so tests can run without network access
to an external service.

If you change an endpoint, update [openapi.yaml](openapi.yaml) and the
[contract tests](openapi_test.go) together. Include the response status,
headers and body for both success and failure cases.

## Check your branch

Install Make, a C compiler for race detection, golangci-lint v2.14.0 and
Docker. Run these checks from the repository root.

```sh
make verify
make lint
make image
```

The optional [pre-commit hook](.pre-commit-config.yaml) runs Go vet for
staged changes to Go code and module files. If you use prek, run
`prek run --all-files` to check the whole tree.

## Open a pull request

Describe the behavior change, any effect on existing clients and how you
verified it. For feed format changes, include a small synthetic input and
the expected counts. Check the [Verify workflow][ci] before requesting
review.

[style]: https://google.github.io/styleguide/go/
[ci]: https://github.com/thirathawat/covid-summary-api/actions/workflows/ci.yml
