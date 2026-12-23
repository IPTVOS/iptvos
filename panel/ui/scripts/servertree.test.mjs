// node --test scripts/*.test.mjs (Node 23.6+ runs the .ts module as is)
// A channel's servers as a tree (src/lib/serverTree.ts, #146): the tree is a view of the engine's model,
// an ordered list with parent pins and the source mode, and every move keeps it a list the engine reads the same.
import test from 'node:test';
import assert from 'node:assert/strict';
import {
  MAX_DEPTH, addServer, canNest, flattenTree, indentServer, lineMoves, moveServer, normaliseTree, outdentServer, removeServer, stepServer,
} from '../src/lib/serverTree.ts';

const r = (id, parent = 0) => ({ id, parent });
const shape = (rows, mode = 'single') => flattenTree(rows, mode).map((n) => `${'-'.repeat(n.depth - 1)}${n.id}`).join(' ');
const pins = (rows) => rows.map((x) => `${x.id}:${x.parent}`).join(' ');

test('one source server: the first is the root, the others below it, pinned ones under their parent', () => {
  const rows = normaliseTree([r(10), r(11), r(12, 11), r(13)], 'single');
  assert.equal(shape(rows), '10 -11 --12 -13');
  const n = flattenTree(rows, 'single');
  assert.deepEqual(n.map((x) => x.parent), [0, 10, 11, 10]);
  assert.deepEqual(n.map((x) => [x.index, x.siblings]), [[0, 1], [0, 2], [0, 1], [1, 2]]);
});

test('the list becomes the tree read top to bottom; pins the engine cannot use pull from the source server', () => {
  // 12 pinned to 13, which comes later: it moves under 13
  assert.equal(pins(normaliseTree([r(10), r(12, 13), r(11), r(13)], 'single')), '10:0 11:0 13:0 12:13');
  // a pin to the source server, to itself, to a server not in the list
  assert.equal(pins(normaliseTree([r(10), r(11, 10), r(12, 12), r(13, 99)], 'single')), '10:0 11:0 12:0 13:0');
  // the source server's own pin goes
  assert.equal(pins(normaliseTree([r(10, 11), r(11)], 'single')), '10:0 11:0');
  // a loop: the first server found in it pulls from the source server
  assert.equal(shape(normaliseTree([r(10), r(11, 12), r(12, 11)], 'single')), '10 -11 --12');
});

test('at most four levels: a deeper pin pulls from the source server', () => {
  const rows = normaliseTree([r(1), r(2), r(3, 2), r(4, 3), r(5, 4)], 'single');
  assert.equal(MAX_DEPTH, 4);
  assert.equal(shape(rows), '1 -2 --3 ---4 -5');
});

test('several source servers: every server is a root and the pins stay for the way back', () => {
  const rows = [r(10), r(11), r(12, 11)];
  assert.deepEqual(normaliseTree(rows, 'multi'), rows);
  assert.equal(shape(rows, 'multi'), '10 11 12');
  assert.equal(shape(normaliseTree(rows, 'single')), '10 -11 --12');
  assert.deepEqual(moveServer(rows, 12, 10, 'inside', 'multi'), rows); // no nesting
  assert.equal(pins(moveServer(rows, 12, 10, 'before', 'multi')), '12:11 10:0 11:0');
  assert.equal(pins(stepServer(rows, 10, 1, 'multi')), '11:0 10:0 12:11');
  assert.deepEqual(lineMoves(rows, 11, 'multi'), { up: true, down: true, indent: false, outdent: false });
});

test('nesting: into a server, not into its own servers, not deeper than four levels', () => {
  const rows = normaliseTree([r(1), r(2), r(3), r(4)], 'single');
  let t = moveServer(rows, 3, 2, 'inside', 'single');
  assert.equal(shape(t), '1 -2 --3 -4');
  t = moveServer(t, 4, 3, 'inside', 'single');
  assert.equal(shape(t), '1 -2 --3 ---4');
  assert.equal(canNest(t, 2, 4, 'single'), false); // into its own servers
  assert.deepEqual(moveServer(t, 2, 4, 'inside', 'single'), t);
  const five = addServer(t, r(5), 'single');
  assert.equal(canNest(five, 5, 4, 'single'), false); // level 5
  assert.deepEqual(moveServer(five, 5, 4, 'inside', 'single'), five);
  assert.equal(shape(moveServer(five, 5, 3, 'inside', 'single')), '1 -2 --3 ---4 ---5');
  // a server with two levels below it fits only up to level 2
  const deep = normaliseTree([r(1), r(2), r(3, 2), r(4, 3), r(6)], 'single');
  assert.equal(canNest(deep, 2, 6, 'single'), false);
});

test('before and after: beside the target, with everything below the moved server', () => {
  const rows = normaliseTree([r(1), r(2), r(3, 2), r(4), r(5, 4)], 'single');
  assert.equal(shape(rows), '1 -2 --3 -4 --5');
  assert.equal(shape(moveServer(rows, 2, 4, 'after', 'single')), '1 -4 --5 -2 --3');
  assert.equal(shape(moveServer(rows, 4, 2, 'before', 'single')), '1 -4 --5 -2 --3');
  assert.equal(shape(moveServer(rows, 5, 3, 'after', 'single')), '1 -2 --3 --5 -4');
  assert.equal(shape(moveServer(rows, 4, 1, 'after', 'single')), '1 -4 --5 -2 --3');
  assert.deepEqual(moveServer(rows, 1, 4, 'after', 'single'), rows); // the source server is not dragged
});

test('a server before the source server becomes the source server; the old one is the first below it', () => {
  const rows = normaliseTree([r(1), r(2), r(3, 2), r(4)], 'single');
  const t = moveServer(rows, 2, 1, 'before', 'single');
  assert.equal(shape(t), '2 -1 -4 -3');
  assert.equal(pins(t), '2:0 1:0 4:0 3:0');
  assert.equal(shape(stepServer(rows, 2, -1, 'single')), '2 -1 -4 -3');
  assert.equal(shape(stepServer(rows, 1, 1, 'single')), '2 -1 -4 -3');
});

test('up, down, indent and outdent as the buttons do them', () => {
  const rows = normaliseTree([r(1), r(2), r(3), r(4, 3)], 'single');
  assert.deepEqual(lineMoves(rows, 1, 'single'), { up: false, down: true, indent: false, outdent: false });
  assert.deepEqual(lineMoves(rows, 2, 'single'), { up: true, down: true, indent: false, outdent: false });
  assert.deepEqual(lineMoves(rows, 3, 'single'), { up: true, down: false, indent: true, outdent: false });
  assert.deepEqual(lineMoves(rows, 4, 'single'), { up: false, down: false, indent: false, outdent: true });
  assert.equal(shape(stepServer(rows, 3, -1, 'single')), '1 -3 --4 -2');
  assert.equal(shape(indentServer(rows, 3, 'single')), '1 -2 --3 ---4');
  assert.equal(shape(outdentServer(rows, 4, 'single')), '1 -2 -3 -4');
  const deep = indentServer(rows, 3, 'single');
  assert.equal(lineMoves(deep, 4, 'single').indent, false);
  assert.equal(shape(outdentServer(deep, 4, 'single')), '1 -2 --3 --4');
});

test('tick and untick: a new server pulls from the source server; the servers below a removed one move up', () => {
  const rows = normaliseTree([r(1), r(2), r(3, 2), r(4, 3)], 'single');
  assert.equal(shape(addServer(rows, r(9, 3), 'single')), '1 -2 --3 ---4 -9');
  assert.deepEqual(addServer(rows, r(2), 'single'), rows);
  assert.equal(shape(removeServer(rows, 3, 'single')), '1 -2 --4');
  assert.equal(shape(removeServer(rows, 1, 'single')), '2 -3 --4');
  assert.equal(pins(removeServer([r(1), r(2), r(3, 2)], 2, 'multi')), '1:0 3:0');
});

test('other fields of a row stay', () => {
  const rows = [{ id: 1, parent: 0, is_source: false }, { id: 2, parent: 1, is_source: false }];
  assert.deepEqual(normaliseTree(rows, 'single'), [{ id: 1, parent: 0, is_source: false }, { id: 2, parent: 0, is_source: false }]);
});

test('the plan in force as rows: the source first, relays under their parents, fallback readers last (#188)', async () => {
  const { planRows } = await import('../src/lib/serverTree.ts');
  const rows = planRows({ source: 5, parents: { 5: 0, 7: 5, 9: 7, 6: 5 }, levels: {}, fallback: [8] });
  assert.deepEqual(rows.map((x) => `${x.id}:${x.role}:${x.parent}:${x.depth}`), ['5:source:0:1', '6:relay:5:2', '7:relay:5:2', '9:relay:7:3', '8:fallback:0:1']);
  // multi mode: every server reads the source, the source node first
  assert.deepEqual(planRows({ source: 3, parents: { 1: 0, 3: 0 }, levels: {} }).map((x) => x.id), [3, 1]);
  // nothing planned
  assert.deepEqual(planRows({ source: 0, parents: {}, levels: {}, fallback: null }), []);
});
