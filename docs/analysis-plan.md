# Analysis plan

**Status: approved by Ryan on merge of the Z1-S2 PR. After that it changes only through a decisions entry written before the run it affects (D9).**

This plan fixes the data, definitions, hypotheses, tests and thresholds before any full-month run. The code that applies it is `spark/zugzwang/sessions.py` (the per-game table) and `spark/zugzwang/estimate.py` (the estimators). Decisions D23-D32 record why each choice was made.

## Data
- **Discovery month: 2026-10. Holdout month: 2026-11 (D23).** The holdout month is not downloaded, sampled or reconciled before the Z2 holdout run; `make sample` refuses it without `-allow-holdout`. 2026-10 day 1 was parsed in Z1, so 2026-10 can only be the discovery month.
- Source: Lichess's monthly standard rated PGN files (CC0). Lichess's Hugging Face Parquet copy must match the parser's game count per day exactly (checked in Z1-S3).
- The parser drops variants, games with a BOT on either side, games with no result, and games with no moves or any move without a clock reading (D21). A parse run fails if more than 1% of games fail to parse (D27).
- The same code runs once on the discovery month and once on the holdout month. The holdout is run only after the discovery analysis is final.

## Row definitions the plan relies on (D21)
The parser writes one row per player per game, keyed by (game_id, color).

| Column | Definition |
| --- | --- |
| game_id | The 8-character suffix of the Lichess Site header |
| player_key | Hex sha256 of a secret salt followed by the lowercased username (D17) |
| utc_start | UTCDate and UTCTime, microseconds, UTC |
| base_seconds, increment_seconds | From TimeControl |
| rating, opponent_rating | Pre-game ratings from WhiteElo and BlackElo |
| score | 1 for a win, 0.5 for a draw, 0 for a loss |
| termination | The Termination header as written (Normal, Time forfeit, Abandoned, Rules infraction, Unterminated) |
| plies | Half-moves played |
| clock_start_s | The player's first clock reading; null if they never moved |
| clock_end_s | The player's last clock reading; null if they never moved |
| lost_on_time | The player lost and termination is Time forfeit |
| mated | The player lost and the last move is marked # (checkmate) |
| moves_san | The moves alone, space-separated SAN, without move numbers, comments or result |

A **move** in this plan is a full move: a player's number of moves is ceil(plies / 2) for white and floor(plies / 2) for black, and "within n moves" means plies <= 2n.

## Speed classes (D24)
From Lichess's estimate, base + 40 x increment, in seconds:

| speed_class | Estimate |
| --- | --- |
| ultrabullet | under 30 |
| bullet | 30 to 179 |
| blitz | 180 to 479 |
| rapid | 480 to 1499 |
| classical | 1500 or more |

The parser's `speed` column keeps D21's four speeds, where bullet includes UltraBullet; the analysis uses `speed_class`, which splits it out. UltraBullet games stay in sessions, gaps and streak counts, but are never an evaluated game for H1, H2 or the loss-type family, never a baseline game, and get no cohort curve. Bullet in every result means 30-179 s.

## Exclusions
- Losses with termination Rules infraction or Unterminated are excluded from all analysis, before sessions are built, and counted by reason. The winner's row of such a game stays.
- Games whose requeue gap is below -60 s overlap the player's previous game (simultaneous games or a bad clock estimate). They are excluded from H2 and counted.

## Definitions (D29)
| Term | Definition |
| --- | --- |
| Expected score | 1 / (1 + 10^((opponent_rating - rating) / 400)), from pre-game ratings. It approximates Glicko-2 and ignores rating deviation. |
| Residual | score - expected score |
| Time used | clock_start_s - clock_end_s + increment_seconds x the player's moves. A player who lost on time has clock_end_s taken as 0. A player who never moved used nothing, or base_seconds if they lost on time. |
| Estimated game end | utc_start + both players' time used (the two rows joined by game_id) |
| Requeue gap | This game's utc_start minus the estimated end of the player's previous game at any speed, in seconds. Null for the player's first game in the input. |
| Session | A player's consecutive games; a new session starts when the requeue gap is 30 minutes (1800 s) or more, or at the player's first game. Sensitivity runs at 15 and 60 minutes are exploratory. |
| Loss streak | The number of the player's immediately preceding games in the session, at any speed, that were losses. A draw or a win ends a streak. |
| Baseline | Per (player, speed_class): the mean residual over that player's games of that speed class that are first in their session or follow a win or draw in the session. A (player, speed_class) needs at least 10 baseline games to contribute to any estimate. |
| Deviation | A game's residual minus its player's baseline for the game's speed class |
| Rating band | floor(rating / 400) x 400 |

## Loss types (D14, D28; a loss can have several)
| Type | Rule |
| --- | --- |
| Blunder | One of the player's moves in the last 20 before the loss cost at least 30 points of win chance (Stockfish, fixed depth). Needs the engine: Z2. Computed by the engine rules (D59) below. |
| Time trouble | Lost on time, or the loser's clock_end_s / clock_start_s is below 0.10 at their last move |
| Cheeky opening or trap | Lost within 20 moves (plies <= 40), mated within 15 (mated and plies <= 30), or the opponent played an opening on the trap list below. A loss with termination Abandoned never gets this type. |
| Humiliation | The opponent had a forced mate for at least 10 of their moves before finishing, or promoted to extra queens or underpromoted while already winning. Needs the engine: Z2. Computed by the engine rules (D59) below. |
| Plain | A loss with none of the types above |

### Engine sample (D65)
Fixed before any population label exists. Blunder and humiliation are labelled on a random sample of the month's losses:
- Eligible: rows of the month with score 0, minus the exclusions above (termination Rules infraction or Unterminated, counted). Losses where the loser made no moves, or whose moves do not replay, stay eligible and are skipped and counted when labelled (no_moves, illegal_moves).
- Rank r = the first 8 bytes, read as a big-endian unsigned integer, of SHA-256("zz-engine-v1:" + game_id + ":" + color).
- Sample: the N eligible losses with the smallest r, ties broken by game_id, then color (a uniform random sample of exactly N, reproducible).
- Probe: the 200 eligible losses with the largest r. It measures time only; its labels are never recorded or used, and it is disjoint from any sample.
- The holdout month uses the same salt, rule and N.
- "Same N" is implemented by D77: the holdout sample reads N's inputs from the 2026-10 probe; 2026-11 has no probe.

### Engine sample size (D66)
N = floor((150,000 - S) / (1.25 x g)), rounded down to a multiple of 100, where g is the mean billed GB-seconds per labelled loss and S the billed GB-seconds of the select phase, both measured by the discovery-month (2026-10) probe on Lambda. 150,000 GB-s is 37.5% of Lambda's monthly free allowance, so the discovery and holdout samples fit in one calendar month; 1.25 is margin for variance and cold starts. If the rule gives 0, no sample is labelled. N is recorded with its inputs when the sample runs. The engine loss types are expected to be underpowered against the 0.01 effect floor at this N; they are reported with their intervals whatever they show, and the engine rules below and the floor do not change because of it.

### Engine rules (D59)
Fixed before any engine run on population data.
- Engine: Stockfish 19, the official release binary stockfish-linux-x86-64-universal, pinned by SHA-256 in engine/Dockerfile. UCI options Threads=1, Hash=16. Before each game `ucinewgame`, then `isready`. Fixed depth 18 (`go depth 18`); the score used is the last `info ... depth 18 ... score` line before `bestmove`.
- Window: the loser's last 20 moves (fewer if they made fewer) and the winner's moves in between and after. Every position is evaluated, from the one before the loser's first window move to the final position. A final position that is checkmate or stalemate is scored without the engine: the mated side 0, stalemate 50.
- Win chance for the side to move, 0 to 100: cp clamped to [-1000, 1000], W = 50 + 50 x (2 / (1 + exp(-0.00368208 x cp)) - 1) (Lichess's formula). A mate score for the side to move is 100; being mated is 0. The other side's win chance is 100 - W.
- Blunder: some loser move in the window has W_loser(before) - W_loser(after) >= 30. The largest drop is stored.
- Humiliation: (a) at 10 or more of the winner's moves in the window, the position before the winner's move has a mate score for the winner; or (b) in the window, the winner promotes to a queen while already having at least one queen, or promotes to a knight, bishop or rook, with W_winner >= 90 in the position before that move.
- What gets labelled: rows with score 0 only, skipping the exclusions (termination Rules infraction or Unterminated, D28). A loss where the loser made no moves is skipped and counted as no_moves. Labels attach to the loser's row (game_id, color).

### Trap list (D26)
Matched on moves_san with + and # removed, as an exact prefix of whole moves. A loss gets the cheeky type from this list only if the opponent is the side that plays the trap; a player who loses with their own trap does not. The list in `spark/zugzwang/traps.py` must equal this table (a test checks).

| Name | SAN prefix | Played by |
| --- | --- | --- |
| Stafford Gambit | e4 e5 Nf3 Nf6 Nxe5 Nc6 | black |
| Englund Gambit | d4 e5 | black |
| Halloween Gambit | e4 e5 Nf3 Nc6 Nc3 Nf6 Nxe5 | white |
| Fried Liver Attack | e4 e5 Nf3 Nc6 Bc4 Nf6 Ng5 d5 exd5 Nxd5 Nxf7 | white |
| Wayward Queen Attack | e4 e5 Qh5 | white |
| Blackburne Shilling Gambit | e4 e5 Nf3 Nc6 Bc4 Nd4 | black |
| Jerome Gambit | e4 e5 Nf3 Nc6 Bc4 Bc5 Bxf7 | white |
| Latvian Gambit | e4 e5 Nf3 f5 | black |
| Elephant Gambit | e4 e5 Nf3 d5 | black |
| Fishing Pole | e4 e5 Nf3 Nc6 Bb5 Nf6 O-O Ng4 | black |
| Bongcloud | e4 e5 Ke2 | white |

## Hypotheses (D30)
- **H1 (primary):** after 2 or more consecutive losses in a session, the next game's residual is below the player's baseline. A treated game is bullet or blitz with a loss streak of at least 2.
- **H2 (primary):** after a loss followed by a requeue under 10 seconds, the next game's residual is below the player's baseline. A treated game is bullet or blitz, its previous game in the session was a loss, its requeue gap is under 10 s, and it does not overlap.
- **Loss-type family (secondary, pre-registered):** for each of the four loss types, the mean deviation of games that follow a loss of that type minus the mean deviation of games that follow a plain loss. An evaluated game is bullet or blitz and its previous game in the session was a loss (at any speed). Four comparisons. The family is run in full once blunder and humiliation exist (Z2); before that only time trouble and cheeky are computable, and "plain" means neither of them.
- **Loss-type family under the engine sample (D67):** all four comparisons use evaluated games whose previous game is a loss in the engine sample (D65). Plain is a sampled loss with none of the four types; one plain group serves the whole family. Holm over the 4 tests as below.
  - Join (D74): a label attaches to the loser's row of its game (game_id, color). The evaluated game is the next game of the same session. The sampled loss's types are its time trouble and cheeky types as defined above, together with the label's blunder and humiliation.
  - Coverage (D74): the family is estimated only if the sample is complete (selected = labelled + skipped), every label matches exactly one row, that row is a loss, and every game found after a sampled loss records a loss as its previous game. Otherwise nothing is estimated.
  - Skipped losses (D74): a sampled loss the labeler skipped (no_moves, illegal_moves) belongs to no group, neither typed nor plain, and is counted. A loss outside the sample belongs to no group, whatever its types.
  - Family size (D75): Holm always covers 4 tests. A comparison whose type group or plain group has no evaluated game is reported as not estimable and enters Holm with p = 1, as does a comparison whose p-value does not exist. Bootstrap replicates in which either group has no game are dropped and counted. There is no minimum group size.

## Statistics (D25, D30)
- **Primary statistic** for H1 and H2: the mean deviation over treated games, pooled over bullet and blitz. The primary family has exactly 2 tests.
- **Intervals:** 95% percentile bootstrap that resamples players with Poisson(1) weights, B = 1000 replicates. Each weight is drawn from xxhash64(player_key, replicate), so a rerun gives identical intervals. A player's baseline uses only their own games, so it is the same in every replicate.
- **p-values:** two-sided z test, estimate divided by the bootstrap standard error.
- **Multiple testing:** Holm at alpha 0.05 within the primary family (2 tests) and within the loss-type family (4 tests).
- **Effect floor:** 0.01 of a game's score (1 percentage point of expected score, about 7 rating points between evenly matched players). A result is **meaningful** only if its Holm-adjusted test rejects at 0.05 and the absolute point estimate is at least 0.01.
- **Confirmed:** meaningful in the discovery month and again in the holdout month, in the same direction. Only confirmed results go on the public page and the resume.

## Secondary and exploratory results
Reported with intervals and unadjusted p-values, labelled exploratory, never "confirmed":
- Per-player means for H1 and H2 (each player's mean deviation, each player weight 1), against heavy players dominating the pooled mean.
- H1 and H2 by speed class (bullet, blitz) and by rating band.
- Session gaps of 15 and 60 minutes instead of 30.
- Cohort curves: speed class x rating band, for bullet, blitz, rapid and classical (no UltraBullet curve); bullet is always reported on its own.

## Live nudge rule
Nudge after a game when the player's estimated next-game residual, given streak, requeue gap and last loss type, is below [nudge threshold: fixed by a decisions entry written before Z3 goes live, from the discovery and holdout results] with an interval that excludes zero. Personal estimates are shrunk toward the cohort curve (empirical Bayes). Nudges come only between games (D10).

## Named confounds and limits
- Weaker opponents after rating drops: handled by expected score.
- Players who keep playing after losses are not a random sample: the comparison is within player, and this is stated as a limitation.
- Heavy players dominate game-level averages: per-player means are reported.
- Engine-based types rest on a sample whose size is fixed before the Z2 engine run.
- Estimated game ends ignore time between moves that the clock does not record, so requeue gaps are approximate; overlaps below -60 s are excluded from H2.
- Sessions are cut at the input's edges: a one-day input cuts them at midnight UTC, a month at the month boundary.

## If H1 and H2 fail
That is the headline ("on Lichess, most tilt is variance"), and the live tool becomes a session coach showing expected versus actual score.
