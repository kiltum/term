## Summary

<!-- What changed and why. Link the issue or ADR if there is one. -->

## Verification

<!-- Exact commands, results and manual checks. Add benchmark numbers for hot paths. -->

```sh
make fmt-check lint test
```

## Checklist

- [ ] One logical change
- [ ] Tests or manual checks cover the behavior and edge cases
- [ ] Tested on the affected platform(s)
- [ ] Protocol/golden/fuzz/ADR/docs updated where the change requires it
- [ ] No secrets, credentials, private paths or captured user data
- [ ] Generated or copied code is MIT-compatible and reviewed for provenance
- [ ] Security-sensitive changes include tests and a careful review

## Assistance (optional)

<!-- Tool/model, if you want to share. Not required; we review the change. -->

Agent-prepared MRs are welcome. See [CONTRIBUTING.md](../CONTRIBUTING.md).
