// k6 script for run.sh: one open-arrival-rate scenario per rate, one after the
// other. Every request is GET /profile as a random synthetic player.
import { check } from 'k6';
import { SharedArray } from 'k6/data';
import exec from 'k6/execution';
import http from 'k6/http';
import { Trend } from 'k6/metrics';

const TIMEOUT_S = 10; // per request, and the pause between two rates
const rates = __ENV.RATES.split(',').map(Number);
const stageS = Number(__ENV.STAGE_SECONDS);
const cookies = new SharedArray('cookies', () => JSON.parse(open('/work/cookies.json')));
const pageMs = new Trend('page_ms', true); // time per request, failed ones included
const doneMs = new Trend('done_ms', true); // when each answer arrived, from its rate's start

const scenarios = {};
// k6 keeps a scenario's own values only for metrics named in a threshold, so
// each one is named here with a limit that always passes: this is no verdict.
const thresholds = {};
rates.forEach((rate, i) => {
  scenarios[`s${i}`] = {
    executor: 'constant-arrival-rate',
    rate,
    timeUnit: '1s',
    duration: `${stageS}s`,
    startTime: `${i * (stageS + TIMEOUT_S)}s`,
    gracefulStop: `${TIMEOUT_S}s`,
    // Enough for answers one second late; beyond that iterations are dropped.
    preAllocatedVUs: Math.min(Math.max(rate, 10), 1000),
  };
  thresholds[`page_ms{scenario:s${i}}`] = ['max>=0'];
  thresholds[`done_ms{scenario:s${i}}`] = ['max>=0'];
  thresholds[`checks{scenario:s${i}}`] = ['rate>=0'];
  thresholds[`dropped_iterations{scenario:s${i}}`] = ['count>=0'];
});

export const options = {
  scenarios,
  thresholds,
  summaryTrendStats: ['p(50)', 'p(95)', 'p(99)', 'max'],
};

export default function () {
  const i = Math.floor(Math.random() * cookies.length);
  const player = `load-${String(i).padStart(5, '0')}`;
  const sent = Date.now();
  const res = http.get('http://site:8080/profile', {
    headers: { Cookie: `zz_session=${cookies[i]}` },
    redirects: 0,
    timeout: `${TIMEOUT_S}s`,
  });
  pageMs.add(res.status ? res.timings.duration : Date.now() - sent);
  doneMs.add(Date.now() - exec.scenario.startTime);
  check(res, {
    "200 with the player's table": (r) =>
      r.status === 200 && r.body.includes(`<strong>${player}</strong>`) && r.body.includes('Losses in a row before the game'),
  });
}

export function handleSummary(data) {
  const values = (metric, i) => data.metrics[`${metric}{scenario:s${i}}`]?.values ?? {};
  const rows = [
    ['rate asked/s', 'rate done/s', 'p50 ms', 'p95 ms', 'p99 ms', 'max ms', 'failed', 'dropped iterations'],
    Array(8).fill('---:'),
  ];
  let oneCleanRate = false;
  rates.forEach((rate, i) => {
    const { passes = 0, fails = 0 } = values('checks', i);
    const times = values('page_ms', i);
    oneCleanRate = oneCleanRate || (passes > 0 && fails === 0);
    // Answers that arrive after the stage ends stretch the window they count over.
    const seconds = Math.max(stageS, (values('done_ms', i).max ?? 0) / 1000);
    rows.push([
      rate,
      (passes / seconds).toFixed(1),
      ...['p(50)', 'p(95)', 'p(99)', 'max'].map((stat) => (times[stat] ?? 0).toFixed(1)),
      fails,
      values('dropped_iterations', i).count ?? 0,
    ]);
  });
  const out = { stdout: rows.map((row) => `| ${row.join(' | ')} |`).join('\n') + '\n' };
  // run.sh fails the run without this file: every rate had a failed check.
  if (oneCleanRate) out['/work/ok'] = '';
  return out;
}
