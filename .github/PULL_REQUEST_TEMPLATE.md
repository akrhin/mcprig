## What changes

<!-- behaviour before and after, in one or two sentences -->

## Changelog

<!-- One Keep a Changelog category — Added, Changed, Deprecated, Removed,
     Fixed or Security — under `## [Unreleased]` in CHANGELOG.md and
     CHANGELOG.ru.md, or None = "no user-visible change" for docs, tests,
     CI, internal refactor or tooling -->

Category: Added / Changed / Deprecated / Removed / Fixed / Security / None

## How it was checked

<!-- paste the gate's exit code and a short excerpt of its log -->

```bash
bash scripts/gate.sh        # gate: gofmt, build, vet, race tests, docs-check, ...
make ci                     # full CI set: golangci-lint + gitleaks + gate
```

## Checklist

- [ ] one meaningful change; commits `type(scope): subject` with a Russian subject per `CONTRIBUTING.md`
- [ ] `docs/en/` and `docs/ru/` updated with the behaviour, or the body says why
      there is nothing to update
- [ ] changelog field filled: one Keep a Changelog category under
      `## [Unreleased]`, or None with "no user-visible change" in the body
- [ ] gate ran, with its exit code and a short log excerpt in the body
- [ ] no secrets or tokens in the diff or the logs
- [ ] `Closes #N`
