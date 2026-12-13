## Summary

<!-- What changed and why. Link the issue or ADR if there is one. -->

## LLM assistance

- [ ] No LLM assistance
- [ ] LLM-assisted (tool/model: )
- [ ] A human has read, understood and tested every changed line

## Verification

<!-- Exact commands and results. Add benchmark numbers for hot paths. -->

```sh
make fmt-check lint test
```

## Checklist

- [ ] One logical change
- [ ] Tested on the affected platform(s)
- [ ] Protocol/golden/fuzz/ADR/docs updated where the change requires it
- [ ] No secrets, credentials, private paths or captured user data
- [ ] Generated or copied code is MIT-compatible and reviewed for provenance
- [ ] Security-sensitive changes include tests and an explicit human review

Agent-prepared MRs are welcome; the human submitter remains accountable. See
[CONTRIBUTING.md](../CONTRIBUTING.md).
