# Findings: does tilt show up in Lichess results?

Zugzwang is not affiliated with Chess.com or Lichess.

**On Lichess, most tilt is variance.** Players did score slightly below their own usual level after a losing run or a very fast requeue, in both months, but by less than the smallest effect we had decided in advance would matter. No type of loss was confirmed to make the next game worse or better.

## The question
After losing, do players score below what their rating and their own past play predict? Does the kind of loss matter?

## The data
Lichess's open database of rated games, two full months. 2026-10 was used to run the analysis first; 2026-11 was held back and run once, to check it.

| month | games kept | players |
| --- | --- | --- |
| 2026-10 | 94,187,253 | 2,146,087 |
| 2026-11 | 94016904 | 2358776 |

Rows: `Spark month job 2026-10 full month:` and `Spark month job 2026-11 full month:`, `parse games kept` and `players`.

## Fixed before looking
[The analysis plan](analysis-plan.md) set these before any full-month run:
- **After a losing run (H1):** the next bullet or blitz game after two or more losses in a row.
- **After a fast requeue (H2):** the next bullet or blitz game started under ten seconds after a loss.
- **Loss types:** blunder, time trouble, cheeky opening or trap, and humiliation, each compared with a plain loss.
- **What counts:** a result must pass a test corrected for the number of tests and be at least one percentage point of a game's score. It is **confirmed** only if it does so in both months, in the same direction.

## Results
Each value is a difference in score per game, where a win is one, a draw a half and a loss zero. Below zero means worse. The brackets are 95% intervals.

| test | 2026-10 | 2026-11 | big enough to matter (either month) | confirmed |
| --- | --- | --- | --- | --- |
| after a losing run (H1) | -0.0009584540284206886 [-0.0012385390805602365, -0.0006911301059656641] | -0.0012483845603392981 [-0.001528775962844035, -0.0009869618024077628] | no | no |
| after a fast requeue (H2) | -0.002178992793584268 [-0.0031840802119116962, -0.0012948081170832337] | -0.0023718076508793674 [-0.003373533967953161, -0.0013044721737997182] | no | no |

Rows: `Holdout 2026-11: confirmation, primary h1` and `primary h2`. Both pass the corrected test in both months; both are far smaller than the floor.

| next game after this loss, against after a plain loss | 2026-10 | 2026-11 | confirmed |
| --- | --- | --- | --- |
| blunder | -0.0024536038771309516 [-0.08285877853951289, 0.08035935624068383] | 0.08084148478093132 [0.0055918040830700046, 0.16060664730258128] | no |
| time trouble | -0.0009093683398589073 [-0.08761155882194215, 0.08033873796550131] | 0.09003904247138925 [0.0039431757465472955, 0.17404573982209648] | no |
| cheeky opening or trap | 0.039114365088004845 [-0.06119721089802995, 0.13295396991988176] | 0.05844690390386942 [-0.033257626869541604, 0.1451224927126507] | no |
| humiliation | -0.049380734627840865 [-0.18443772225502106, 0.08139414384217197] | 0.13392599337345185 [0.0019633371447187573, 0.26015491771256843] | no |

Rows: `Holdout 2026-11: confirmation, loss_types` (one per type). Some 2026-11 intervals lie above zero, but none passes the test corrected for four comparisons, and 2026-10 did not show the same.

## What this does not show
- It covers one site, Lichess. It says nothing about Chess.com or over-the-board play.
- It is observational. Players who keep playing after a loss are not a random set, so none of this shows cause.
- A small average can hide large differences between players. Some may tilt badly while others play better.
- The loss types rest on a small engine-labelled sample of losses in each month, so their intervals are wide. "Not confirmed" does not mean "no effect".

## How it was run
1. A Go parser on AWS Fargate turned each month's games into Parquet on S3.
2. PySpark on Fargate built sessions and baselines and ran the tests, resampling players to get the intervals.
3. Stockfish 19 on AWS Lambda labelled a random sample of losses; one workflow ran the held-back month.
