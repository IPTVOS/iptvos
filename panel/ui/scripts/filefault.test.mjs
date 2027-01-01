// What is wrong with a movie's file, in words (src/lib/fileFault.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { faultText } from '../src/lib/fileFault.ts';

const t = (k, a) => k + (a ? JSON.stringify(a) : '');

test('a short file says how much of it plays', () => {
  assert.equal(faultText('short', '2480/7085', t), 'admin.vf_short{"got":"0:41:20","want":"1:58:05"}');
  assert.equal(faultText('short', undefined, t), 'admin.vf_short{"got":"?","want":"?"}');
});

test('the other reasons leave their detail out', () => {
  assert.equal(faultText('damaged', 'Invalid NAL unit size', t), 'admin.vf_damaged');
});
