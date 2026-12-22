# Findings: does tilt show up in Lichess results?

Zugzwang is not affiliated with Chess.com or Lichess.

**We did not confirm a meaningful average drop after losses.** In bullet and blitz combined, players scored slightly below their own baseline after a losing run and after a very fast requeue, in both months. Both drops were smaller than the floor we had set in advance. Our method can hide or imitate an effect of about that size, so this does not show that tilt is absent.

## The question
After losing, do players score below what their rating and their own past play predict? Does the kind of loss matter?

## The data
Lichess's open database of rated games, two full months. 2026-10 was used to run the analysis first; 2026-11 was held back and run once, to check it.

| month | games kept | players |
| --- | --- | --- |
| 2026-10 | 94,187,253 | 2,146,087 |
| 2026-11 | 94,016,904 | 2,358,776 |

Rows: `Spark month job 2026-10 full month:` and `Spark month job 2026-11 full month:`, `parse games kept` and `players`. Each test rests on far fewer games than this; the counts are with the results.

## Fixed before looking
[The analysis plan](analysis-plan.md) set these before any full-month run:
- **Baseline:** a player's average result, against what the ratings predict, in games that start a session or follow a win or draw.
- **After a losing run (H1):** the next bullet or blitz game after two or more losses in a row.
- **After a fast requeue (H2):** the next bullet or blitz game started under ten seconds after a loss.
- **Loss types:** blunder, time trouble, cheeky opening or trap, and humiliation, each compared with a plain loss.
- **What counts:** a result must pass a test corrected for the number of tests and be at least 0.01 of a game's score (the floor). It is **confirmed** only if it does so in both months, in the same direction.

The plan also said that if H1 and H2 both failed, the headline would be "most tilt is variance". These tests cannot support that sentence, so we do not use it.

## Results
Each value is a difference in score per game, where a win is one, a draw a half and a loss zero. Below zero means worse. The brackets are 95% intervals.

### After a losing run, after a fast requeue

| test | month | difference | games tested | players |
| --- | --- | --- | --- | --- |
| losing run (H1) | 2026-10 | -0.0009584540284206886 [-0.0012385390805602365, -0.0006911301059656641] | 19,413,375 | 710,921 |
| losing run (H1) | 2026-11 | -0.0012483845603392981 [-0.001528775962844035, -0.0009869618024077628] | 19,168,660 | 736,018 |
| fast requeue (H2) | 2026-10 | -0.002178992793584268 [-0.0031840802119116962, -0.0012948081170832337] | 1,179,722 | 275,007 |
| fast requeue (H2) | 2026-11 | -0.0023718076508793674 [-0.003373533967953161, -0.0013044721737997182] | 1,200,785 | 284,492 |

Rows: `Discovery 2026-10: H1` and `H2`, `Holdout 2026-11: H1` and `H2`. All four pass the corrected test, so chance alone is an unlikely explanation. All four are below the floor, so **neither is confirmed**.

### Kinds of loss: the sample was too small to tell

| next game after this loss, against after a plain loss | month | difference | games, both groups | players, larger group |
| --- | --- | --- | --- | --- |
| blunder | 2026-10 | -0.0024536038771309516 [-0.08285877853951289, 0.08035935624068383] | 934 | 762 |
| blunder | 2026-11 | 0.08084148478093132 [0.0055918040830700046, 0.16060664730258128] | 906 | 739 |
| time trouble | 2026-10 | -0.0009093683398589073 [-0.08761155882194215, 0.08033873796550131] | 734 | 563 |
| time trouble | 2026-11 | 0.09003904247138925 [0.0039431757465472955, 0.17404573982209648] | 728 | 562 |
| cheeky opening or trap | 2026-10 | 0.039114365088004845 [-0.06119721089802995, 0.13295396991988176] | 403 | 233 |
| cheeky opening or trap | 2026-11 | 0.05844690390386942 [-0.033257626869541604, 0.1451224927126507] | 412 | 247 |
| humiliation | 2026-10 | -0.049380734627840865 [-0.18443772225502106, 0.08139414384217197] | 242 | 170 |
| humiliation | 2026-11 | 0.13392599337345185 [0.0019633371447187573, 0.26015491771256843] | 250 | 165 |

Rows: `Discovery 2026-10: family` and `Holdout 2026-11: family`, one per type. **None is confirmed**, and none passes the corrected test in either month. The intervals are many times wider than the floor, so these rows neither show an effect nor rule one out.

The four rows of a month are not four separate pieces of evidence. All are measured against one small group, the games after a plain loss, so if that group happens to do badly, all four rise together. The sample held 293 plain losses in 2026-10 and 279 in 2026-11 (`sampled losses per type`), and not all of them were followed by a game we could use.

## How far to trust the method
We ran synthetic players, whose true strength we know, through the same session and estimate code. **These numbers come from our assumptions. They are not measurements of players.** The main one is that a loss to an equal opponent costs 5.8 rating points.

| synthetic players | H1 reports | H2 reports |
| --- | --- | --- |
| no tilt | +0.0123 (standard error 0.0011) | +0.0101 (0.0013) |
| a true drop of 0.01 after losses | +0.0026 (0.0011) | -0.0000 (0.0012) |
| no tilt, small day-to-day swings in form (25 rating points) | +0.0068 (0.0012) | +0.0066 (0.0013) |
| no tilt, larger day-to-day swings in form (50 rating points) | -0.0099 (0.0012) | -0.0036 (0.0013) |

A method without bias would report zero for every row but the second, and -0.01 there. Three things push it off:
- **Rating lag hides tilt.** A rating falls during a losing run. A player of unchanged strength then looks better than expected.
- **Short histories hide tilt.** The baseline comes from the same limited set of games as the losing runs, which pushes the comparison upwards. With ratings that never move, H1 still reports +0.0066 (0.0012). With ten times as many games per player, that falls to +0.0002 (0.0011).
- **Bad days imitate tilt.** On an off day a player loses more, and so has more games after losses, without the losses causing anything.

We do not know how strong each one is in the real data, so we have not corrected the results for them. The small drops above could be a larger drop partly hidden, or no tilt at all.

The code is `spark/tests/no_tilt_sim.py`, and the first lines of `spark/tests/test_no_tilt_bias.py` say how to rerun it. The synthetic players all play one speed, never draw, and stop playing at random.

## Other limits
- It covers one site, Lichess. It says nothing about Chess.com or over-the-board play.
- It is observational. Players who keep playing after a loss are not a random set, so none of this shows cause.
- A small average can hide large differences between players. Some may tilt badly while others play better.
- Two planned analyses were not run: sessions cut at 15 and 60 minutes instead of 30, and curves by speed and rating group.

## How it was run
1. A Go parser on AWS Fargate turned each month's games into Parquet on S3.
2. PySpark on Fargate built sessions and baselines and ran the tests, resampling players to get the intervals.
3. Stockfish 19 on AWS Lambda labelled a random sample of losses; one workflow ran the held-back month.
