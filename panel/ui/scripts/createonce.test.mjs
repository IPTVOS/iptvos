// Saving a new channel again after a later step of the Save failed (src/lib/createOnce.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { createOnce } from '../src/lib/createOnce.ts';

/** A panel that knows slugs, and answers a taken one as the real one does. */
function panel() {
  const channels = new Map();
  let next = 1;
  return {
    channels,
    steps: (slug, name) => ({
      create: async () => {
        if ([...channels.values()].some((c) => c.slug === slug)) throw new Error('taken');
        const c = { id: next++, slug, name };
        channels.set(c.id, c);
        return c;
      },
      change: async (id) => Object.assign(channels.get(id), { name }),
      remove: async (id) => channels.delete(id),
    }),
  };
}

test('a second Save goes on with the channel the first one made', async () => {
  const p = panel(), done = { current: null };
  const first = await createOnce(done, { slug: 'demo', type: 'live', servers: [1] }, p.steps('demo', 'Demo'));
  assert.equal(first.resumed, false);
  const again = await createOnce(done, { slug: 'demo', type: 'live', servers: [1] }, p.steps('demo', 'Demo 2'));
  assert.deepEqual([again.resumed, again.saved.id, p.channels.size, p.channels.get(1).name], [true, 1, 1, 'Demo 2']);
});

test('another slug or other servers: the channel is made anew, the first one is gone', async () => {
  const p = panel(), done = { current: null };
  await createOnce(done, { slug: 'demo', type: 'live', servers: [1] }, p.steps('demo', 'Demo'));
  await createOnce(done, { slug: 'demo', type: 'live', servers: [1, 2] }, p.steps('demo', 'Demo'));
  const last = await createOnce(done, { slug: 'other', type: 'live', servers: [1, 2] }, p.steps('other', 'Demo'));
  assert.deepEqual([last.resumed, [...p.channels.values()].map((c) => c.slug)], [false, ['other']]);
});

test('a slug of another channel stays refused, and nothing is remembered', async () => {
  const p = panel(), done = { current: null };
  p.channels.set(99, { id: 99, slug: 'demo', name: 'Theirs' });
  await assert.rejects(createOnce(done, { slug: 'demo', type: 'live', servers: [] }, p.steps('demo', 'Demo')), /taken/);
  assert.equal(done.current, null);
});

test('the stored channel is gone: a new one is made; another failure stays one', async () => {
  const p = panel(), done = { current: null }, want = { slug: 'demo', type: 'vod', servers: [] };
  await createOnce(done, want, p.steps('demo', 'Demo'));
  const fails = (status) => ({ ...p.steps('demo', 'Demo'), change: async () => { throw Object.assign(new Error('no'), { status }); } });
  await assert.rejects(createOnce(done, want, fails(400)), /no/);
  assert.equal(done.current.id, 1);
  p.channels.clear();
  const again = await createOnce(done, want, fails(404));
  assert.deepEqual([again.resumed, again.saved.id, done.current.id], [false, 2, 2]);
});
