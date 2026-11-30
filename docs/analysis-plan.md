# Analysis plan

**Status: DRAFT, not approved.** Z1 session 2 turns this into the final plan and Ryan approves it before any full-month run (D9). Until then every number below is a proposed default. After approval, changes need a decisions entry written before the run they affect.

## Data
- Discovery month: [YYYY-MM, to fill in Z1-S2; a recent full month]. Holdout month: [YYYY-MM, the month after]. The holdout is not opened until the discovery analysis is final.
- Standard rated games only; games with a BOT on either side are dropped; games before April 2017 have no clocks and are not used.
- Lichess's Hugging Face Parquet copy must match the parser's game count per day exactly.

## Definitions
| Term | Definition |
| --- | --- |
| Session | A player's consecutive games with gaps under 30 minutes (sensitivity: 15 and 60) |
| Expected score | 1 / (1 + 10^((R_opp - R_self) / 400)) from pre-game ratings; approximates Glicko-2, ignores rating deviation |
| Residual | Actual score (1, 0.5, 0) minus expected score |
| Baseline | The player's mean residual over games that are not after a loss in the same session |
| Requeue gap | Seconds from the end of one game to the start of the next (game end estimated from start time plus clock use) |
| Cohorts | Time control (bullet, blitz, rapid, classical) x rating band (400-point bands); bullet always reported on its own |

## Loss types (D14; a loss can have several)
| Type | Rule |
| --- | --- |
| Blunder | One of the player's moves in the last 20 before the loss cost at least 30 points of win chance (Stockfish, fixed depth) |
| Time trouble | Lost on time, or under 10% of the starting clock at the move that cost the game |
| Cheeky opening or trap | Lost within 20 moves, mated within 15, or lost to an opening on the trap list (to fix here: e.g. Stafford, Englund, Halloween gambits) |
| Humiliation | The opponent had a forced mate for at least 10 of their moves before finishing, or promoted to extra queens or underpromoted while already winning |
| Plain | None of the above |

## Hypotheses
- H1 (primary): after 2+ consecutive losses in a session, the next game's residual is below the player's baseline. Bullet and blitz.
- H2 (primary): after a loss followed by a requeue under 10 seconds, the next game's residual is below the player's baseline. Bullet and blitz.
- The significance level is split between H1 and H2 (Holm).
- Loss-type family (secondary): the next-game residual after each loss type versus after a plain loss; 4 comparisons, Holm-corrected.
- Effect floor: a finding must exceed [1 point of expected score, to confirm] in magnitude to be reported as meaningful.

## Method
- 95% intervals by a bootstrap that resamples players (Poisson bootstrap in Spark).
- Results reported per game and per player.
- The same code runs once on the holdout month. Only results that replicate go on the public page and the resume.

## Live nudge rule
Nudge after a game when the player's estimated next-game residual, given streak, requeue gap and last loss type, is below [threshold] with an interval that excludes zero. Personal estimates are shrunk toward the cohort curve (empirical Bayes).

## Named confounds
- Weaker opponents after rating drops (handled by expected score).
- Players who keep playing after losses are not a random sample (within-player comparison; stated as a limitation).
- Heavy players dominate game-level averages (per-player reporting).
- Engine-based types rest on a sample whose size is fixed here before the run.

## If H1 and H2 fail
That is the headline ("on Lichess, most tilt is variance"), and the live tool becomes a session coach showing expected versus actual score.
