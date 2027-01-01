// What is wrong with a movie's file, in words (src/lib/fileFault.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { faultText, faultWatch, unanswered } from '../src/lib/fileFault.ts';

const t = (k, a) => k + (a ? JSON.stringify(a) : '');

test('a short file says how much of it plays', () => {
  assert.equal(faultText('short', '2480/7085', t), 'admin.vf_short{"got":"0:41:20","want":"1:58:05"}');
  assert.equal(faultText('short', undefined, t), 'admin.vf_short{"got":"?","want":"?"}');
});

test('the other reasons leave their detail out', () => {
  assert.equal(faultText('damaged', 'Invalid NAL unit size', t), 'admin.vf_damaged');
});

test('a check is answered once the file says something else, or is gone', () => {
  const bad = { engine_id: 4, fault: 'short', fault_detail: '10/20', fault_at: '2027-01-01T00:00:00Z' };
  const w = [faultWatch(bad, 1000), faultWatch({ engine_id: 5 }, 1000)];
  assert.equal(w[0].until, 121_000);
  assert.deepEqual(unanswered(w, [bad, { engine_id: 5 }]), w);
  assert.deepEqual(unanswered(w, [{ engine_id: 4 }, { engine_id: 5 }]), [w[1]]);
  assert.deepEqual(unanswered(w, [{ ...bad, fault_detail: '12/20' }]), []);
});
