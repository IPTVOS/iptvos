// Keys in lists, menus and dialogs (src/lib/keys.ts).
import test from 'node:test';
import assert from 'node:assert/strict';
import { escapeList, keyIsTaken } from '../src/lib/keys.ts';

const press = (open) => {
  const did = [];
  escapeList({ preventDefault: () => did.push('prevent'), stopPropagation: () => did.push('stop') }, open, () => did.push('close'));
  return did.join();
};

test('Escape closes an open list only, and the dialog once the list is closed', () => {
  assert.equal(press(true), 'prevent,stop,close');
  assert.equal(press(false), 'close');
});

test('the player leaves keys in fields, dialogs and menus alone', () => {
  // an element inside `inside`: matches when the selector names it
  const at = (inside) => ({ closest: (sel) => (sel.split(', ').includes(inside) ? {} : null) });
  for (const x of ['input', 'select', 'textarea', '[role=dialog]', '[role=menu]']) assert.equal(keyIsTaken(at(x)), true, x);
  assert.equal(keyIsTaken(at('body')), false);
});
