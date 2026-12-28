# Pending: z4-s07-readme-live (2026-12-27)

## Decision entries
None.

## For docs/STATUS.md
- Done: README.md (live address, two screenshots of an invented player, "Live and under load", no more "not live"); docs/plan.md (dropped promises removed, replay used invented games, deploy marked done 2026-12-27); docs/live-host.md (switching on worked; domain and restore untried); docs/img/session.png and docs/img/profile.png.
- Resolved: the README's commented line for the address and screenshots.
- Deviations: (1) the headless browser under ~/.cache/ms-playwright lacks libnspr4, libnss3, libnssutil3 and libasound on the laptop, so the same binary ran inside the Playwright image already on the laptop (no network, nothing pulled or installed). (2) README "Run the site" also says that queued games and backups outlive account deletion for a while, because the site is now live. (3) The deploy step in docs/plan.md is numbered 3, after the dropped delay test step went. (4) docs/plan.md's architecture line about the replayer also said real games; corrected. (5) CI not watched (launch prompt).
- Not verified: that a real game has gone through the live site; that the alarm email subscription is confirmed and that a daily backup has run (the README describes both from the Terraform); how the README renders on GitHub. The session only got 200 from the live /healthz.
- Open issue: infra/bootstrap/README.md:51 still says `live_host_enabled` is off (out of scope here).

## For METRICS.md
Nothing measured.

## For docs/resume_log.md
No entry: docs only.
