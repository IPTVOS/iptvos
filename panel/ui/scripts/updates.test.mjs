// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// Maintenance › Updates (#184, src/lib/updateView.ts): a running update is the terminal, a finished one stays
// for two minutes after it ended and then becomes one line, a failed one stays until dismissed, a job the
// host never picked up is not running.
import test from 'node:test';
import assert from 'node:assert/strict';
import { SHOW_FINISHED_MS, STALE_QUEUED_MS, jobRunning, updateView } from '../src/lib/updateView.ts';

const T0 = Date.parse('2026-12-19T10:00:00Z');
const iso = (ms) => new Date(ms).toISOString();
const job = (status, extra = {}) => ({ id: 'j1', status, created: iso(T0), ...extra });

test('no job: nothing', () => {
  assert.deepEqual(updateView(null, T0, null), { kind: 'none' });
});

test('queued and running show the terminal; a queued job the host never took is stale', () => {
  assert.equal(updateView(job('running'), T0 + 60_000, null).kind, 'running');
  assert.equal(updateView(job('queued'), T0 + 60_000, null).kind, 'running');
  assert.equal(jobRunning(job('queued'), T0 + STALE_QUEUED_MS + 1), false);
  assert.deepEqual(updateView(job('queued'), T0 + STALE_QUEUED_MS + 1, null), { kind: 'line', outcome: 'stale' });
  assert.equal(jobRunning(job('running'), T0 + 3_600_000), true, 'a long update still runs');
});

test('a finished update stays two minutes after it ended, then is one line', () => {
  const ended = T0 + 5 * 60_000;
  const j = job('done', { ended: iso(ended) });
  assert.deepEqual(updateView(j, ended + 1000, null), { kind: 'finished', until: ended + SHOW_FINISHED_MS });
  assert.deepEqual(updateView(j, ended + SHOW_FINISHED_MS, null), { kind: 'line', outcome: 'done' });
});

test('without an end time the start counts (an older panel)', () => {
  assert.equal(updateView(job('done'), T0 + 60_000, null).kind, 'finished');
  assert.equal(updateView(job('done'), T0 + SHOW_FINISHED_MS + 1, null).kind, 'line');
});

test('a failed update stays until that job is dismissed', () => {
  const j = job('failed', { ended: iso(T0) });
  assert.deepEqual(updateView(j, T0 + 86_400_000, null), { kind: 'failed' });
  assert.deepEqual(updateView(j, T0 + 86_400_000, 'other-job'), { kind: 'failed' });
  assert.deepEqual(updateView(j, T0, 'j1'), { kind: 'line', outcome: 'failed' });
});

// The Stable entry of the release channel select (#195, src/lib/releaseChannel.ts): only a check that saw no
// stable release disables it; unknown (not checked yet, or the check could not tell) is checked on the switch.
test('Stable: published, not published, unknown', async () => {
  const { stableOption, noStableYet } = await import('../src/lib/releaseChannel.ts');
  assert.deepEqual(stableOption('beta', 'published'), { disabled: false, label: 'admin.updp_stable' });
  assert.deepEqual(stableOption('beta', 'none'), { disabled: true, label: 'admin.updp_stable_none' });
  for (const unknown of [undefined, '']) {
    assert.deepEqual(stableOption('beta', unknown), { disabled: false, label: 'admin.updp_stable_unknown' });
    assert.equal(noStableYet('beta', unknown), false, 'unknown is not "no stable release yet"');
  }
  assert.equal(noStableYet('beta', 'none'), true);
  assert.deepEqual(stableOption('stable', 'none'), { disabled: false, label: 'admin.updp_stable' }, 'a panel on Stable shows it plainly');
});
