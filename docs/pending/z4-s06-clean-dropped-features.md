# Pending notes: z4-s06-clean-dropped-features (2026-12-25)
Stacked on PR #67 (z3-s03q-stuck-players). To fold into docs/STATUS.md.

## Done
- internal/web/templates/profile.html: the "Based on" column is gone.
- internal/web/profile.go, web.go: a profile view no longer reads `cohort_curves`; `fill` takes no curves. The table, `Store.CohortCurves` and `tilt.Shrink`'s prior stay, unused by the site (D120).
- internal/web/web_test.go: `TestCohortCurveReplacesPersonalOnly` is now `TestProfileIgnoresCohortCurves`.
- Resolves the open question "Profile: the "Based on" column reads "personal only" in every row ... Remove it?". The second half of that bullet (the blitz caveat shown under bullet) stays open.

## Deviations from brief
- README.md unchanged: neither this branch nor origin/main had "population curve", "delay test", "planned" or "cohort" text in it.
- The brief listed profile_test.go and public_test.go. The assertion on "personal only" was in web_test.go, so that test was rewritten; public_test.go had none.
- CI not watched (launch prompt).

## Checks
- `GOFLAGS=-p=2 make check` exit 0: lint pass (holdout-test.sh skipped its gate and chain parts, no jq here); Go tests pass with -race (some packages cached); ruff pass; pytest 110 passed, 8 skipped. 327 `func Test` lines, TestMain left out (`git grep -h '^func Test' -- '*_test.go'`).

## Not verified
- /profile in a browser, at phone width.

## Decisions
None.
