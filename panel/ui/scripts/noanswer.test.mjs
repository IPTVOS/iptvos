// A request without an answer of the panel: nobody knows whether it was carried out.
import test from 'node:test';
import assert from 'node:assert/strict';
import { ApiError, noAnswer } from '../src/lib/api.ts';

test('a dropped connection and a proxy in front of the panel leave a change unclear', () => {
  assert.equal(noAnswer(new TypeError('Failed to fetch')), true);
  assert.equal(noAnswer(new ApiError(502, 'error', 'Bad Gateway')), true);
  assert.equal(noAnswer(new ApiError(524, 'error', 'HTTP 524')), true);
});

test('an answer of the panel is clear', () => {
  assert.equal(noAnswer(new ApiError(403, 'error.forbidden', 'No permission')), false);
  assert.equal(noAnswer(new ApiError(500, 'error.internal', 'Internal error')), false);
  assert.equal(noAnswer(new ApiError(413, 'error', 'Payload Too Large')), false); // refused before the panel saw it
});
