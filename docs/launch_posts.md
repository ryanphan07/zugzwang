# Launch post drafts

Drafts for Ryan to edit and post once the site is live. Nothing here has been posted.

Before posting:
- Replace every `[https://<live-url>]`, and run `make play-check` with real games first: the live tool has so far run only against a fake Lichess.
- Rewrite each draft in your own voice. Some communities restrict AI-written posts; check the rules that day.
- Lichess: its blog etiquette page says posts that appear to mainly focus on promotion may have their reach restricted. Keep the finding first.
- Chess.com: the [User Agreement](https://www.chess.com/legal/user-agreement), section 4.C, restricts advertising, including in blogs. A post linking to a Lichess-only tool may be removed or count against the account. The safer version drops the last section and both links.
- Reddit r/chess: accounts with no history there may not self-promote. Ask the moderators by modmail first.
- Reddit r/dataisbeautiful: post the chart (`docs/img/findings.svg` exported as PNG) as an image, then add the top-level comment at once.

---

## Lichess Community Blog

**Title: I tested chess tilt on two months of Lichess games. The drop was smaller than the bar I set.**

Most of us know the feeling. You lose two games, you hit "new game" at once, and you are sure you are now playing worse. I wanted to know whether that shows up in results.

**The question.** After losing, do players score below what their rating and their own past play predict? And does the kind of loss matter?

**The data.** Lichess publishes every rated game in an open database under CC0. I used two full months, 2026-10 and 2026-11: more than 188 million games kept after filtering. Each test rests on a smaller slice, about 19 million games for losing runs and about 1.2 million for fast new games.

**Deciding the rules first.** Before any full-month run, I wrote down the definitions, the tests and the smallest drop that would count: 0.01 of a game's score, which is 1 point per 100 games. 2026-10 was used to run the analysis. 2026-11 was held back and run once. A result was confirmed only if it cleared the bar in both months.

**The two main tests.**

| next game | 2026-10 | 2026-11 |
| --- | --- | --- |
| after two or more losses in a row | 0.10 points per 100 games lower | 0.12 lower |
| started under 10 seconds after a loss | 0.22 lower | 0.24 lower |

Each drop is statistically significant (p < 0.001 after correcting for multiple tests), so chance alone is an unlikely explanation. Each is also far below the bar. With this many games, "significant" and "big enough to notice" are very different things.

**What this does not mean.** It does not show that tilt is absent. I ran synthetic players with a known strength through the same code, and the method can report a difference where there is none, or hide a true one, by about as much as the bar. A rating falls during a losing run, which makes the next games look better than they are. Bad days can look like tilt. A small average can also hide players who tilt badly. In an exploratory look, blitz players scored below their usual level and bullet players slightly above it, and I do not know why.

**Kinds of loss.** I also compared blunders, time trouble, cheeky openings and traps, and humiliations with plain losses. Stockfish 19, running on AWS Lambda, labelled the blunders and humiliations in a random sample of losses. None of the four was confirmed, and the sample was far too small to settle it either way.

**The session coach.** If you sign in with Lichess and press "Follow my games", the session page shows your actual score next to the score your ratings predicted, after each finished rated game. From 10 games it also shows the longer run. It never acts during a game, sends you nothing and does not tell you to stop. It follows a limited number of players at once, so you may land on a waiting list.

**Your data.** Sign-in asks for one permission, `challenge:read` (reading incoming challenges), the smallest that covers Lichess's live event stream. Zugzwang never plays or changes anything for you. Opponents are stored only as salted hashes, without names. "Sign out and delete my data" removes your database rows right away and revokes the access. Two things last longer: followed games stay in a message queue for up to about 8 days, and database backups are gone after about 7 days. A daily count of first sign-ins, naming nobody, is kept.

**Open source.** A Go parser, PySpark for the statistics, Terraform for AWS. I designed and directed the work; Claude Code wrote the code.

- Findings, with intervals and limits: `[https://<live-url>]/findings`
- Session coach: `[https://<live-url>]/session`
- Code: https://github.com/ryanphan07/zugzwang

Zugzwang is not affiliated with Chess.com or Lichess.

---

## Chess.com Blog

**Title: Three losses in a row: is it tilt, or just chess?**

You drop three games and it feels like something has gone wrong with your head. Sometimes it has. But losing runs also happen to players who are thinking perfectly clearly.

**What your rating already predicts.** Before each game, your rating and your opponent's give an expected score between 0 and 1. Against an equally rated opponent it is 0.5. Your actual score is 1 for a win, 0.5 for a draw and 0 for a loss. The gap between the two, over many games, is what matters.

**Streaks happen by chance.** Take three games, picked in advance, against equal opponents. Even with no tilt at all, you lose all three at most about 1 time in 8, and draws make it rarer. Play a few hundred games and you should expect to meet that run many times. Remembering those runs and forgetting the ordinary ones is very easy to do.

**What a large study showed.** I analyzed more than 188 million rated games from Lichess's open database, over two months. I fixed the rules before looking, including how big a drop had to be to count: 1 point per 100 games.

After two or more losses in a row, players scored about 0.1 points per 100 games below their own usual level. In games started under ten seconds after a loss, about 0.2 points below. Both drops showed up in both months and are unlikely to be chance. Both are far too small to reach the bar.

**One catch.** Your rating drops while you are losing. If your real strength has not changed, you are now slightly underrated, so your next games flatter you. That can hide some tilt. Other effects push the opposite way: a bad day produces both more losses and more games after losses. So this is not proof that you never tilt. It says that no meaningful average drop was confirmed, in Lichess games, with this method. It was not tested on Chess.com games.

**What I would take from it.** A losing run on its own is weak evidence that you are playing badly. If you feel rattled, taking a break costs you nothing. But the streak alone does not prove anything.

**The tool, and why it uses Lichess sign-in.** I built a small session coach that shows your actual score next to your predicted score, with no advice attached. It signs you in through Lichess only. I applied for Chess.com sign-in access and did not get it, so other players cannot connect a Chess.com account. Chess.com games appear on one profile only, mine, read from the public data for my own account.

- Full findings: `[https://<live-url>]/findings`
- Code: https://github.com/ryanphan07/zugzwang

Zugzwang is not affiliated with Chess.com or Lichess.

---

## Reddit r/chess

**Title: We analyzed 100M+ games to test whether chess tilt is real—here is what the data showed**

I'm the person who built this, so take that into account.

I took two full months of rated games from Lichess's open database (more than 188 million after filtering) and asked: after losing, do people score below what their rating and their own history predict?

The rules were written down before the full runs, including the smallest drop that would count (1 point per 100 games). The second month was held back and run once as a check.

**Results:**

- Next game after 2+ losses in a row: about **0.1 points per 100 games** worse than usual.
- Next game started under 10 seconds after a loss: about **0.2 points** worse.
- Both showed up in both months and are unlikely to be chance. Both are far below the bar, so neither counts as confirmed.
- Blunders, time trouble, opening traps and humiliating losses, compared with a plain loss: nothing confirmed, and the sample was too small to tell.

**Please don't read this as "tilt is fake".** The method has a bias about as big as the bar, in either direction. For example, your rating falls while you lose, which makes your next games look better. An average over hundreds of thousands of players can also hide the people who really do melt down. And blitz and bullet pointed in opposite directions in a side analysis that I can't explain yet.

There is also a small session page: sign in with Lichess and see your actual score next to your rating's prediction as you play. It never acts during a game and gives no advice.

Findings, limits included: `[https://<live-url>]/findings`
Code: https://github.com/ryanphan07/zugzwang

What I'd like to hear: does this match your experience? If you are sure you tilt, what sets it off? And what would you test differently?

Zugzwang is not affiliated with Chess.com or Lichess.

---

## Reddit r/dataisbeautiful

**Title: [OC] Does chess "tilt" show up in 188 million games? Both drops were far smaller than the bar set in advance**

*Image: the findings chart.*

**Top-level comment (post immediately):**

**Data Source:** database.lichess.org, Lichess's open database of rated games (CC0), months 2026-10 and 2026-11.

**Tools:** Go, PySpark, Stockfish 19, AWS Lambda, Terraform. I designed and directed the work; Claude Code wrote the code.

**Visualization:** an SVG findings chart, generated by a small Go program from the recorded results.

**How to read it:** each value is the difference between a player's score (win 1, draw 0.5, loss 0) and their own usual level against rating expectation. Below zero is worse. The floor, fixed before any full-month run, is 0.01, or 1 point per 100 games.

**Pipeline:**

1. A Go parser on AWS Fargate streams each monthly zstd-compressed PGN file, without storing it, and writes one Parquet row per player per game to S3.
2. PySpark on Fargate splits games into sessions (a 30-minute gap ends one), builds each player's baseline and runs the tests.
3. Stockfish on AWS Lambda labels a random sample of losses (2,200 in the first month).
4. Terraform defines the infrastructure, and changes are applied from CI after manual approval.

**Statistics:**

- One player's games are related to each other, so treating every game as independent can give intervals that are too narrow. The bootstrap therefore resamples players, with Poisson(1) weights drawn from a hash, 1,000 replicates, so reruns give identical intervals.
- Holm correction within each family of tests.
- A discovery month and a holdout month run once. "Confirmed" required clearing the floor in both, in the same direction.

**Results:** after 2+ losses in a row, about 0.1 points per 100 games lower; after a new game within 10 seconds of a loss, about 0.2 lower. Both are statistically significant (p < 0.001 after Holm) and both are under the floor.

**Caveat:** simulations with synthetic players show the method can be off by about the size of the floor, in either direction. This is not evidence that tilt is absent, and it is observational, so it shows no cause.

Method and limits: `[https://<live-url>]/findings`
Code: https://github.com/ryanphan07/zugzwang

Zugzwang is not affiliated with Chess.com or Lichess.
