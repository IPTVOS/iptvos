// The portal for set-top boxes runs in the old WebKit of the boxes: its
// script stays ES5. This reads it with the parser of the build and names
// every piece of newer syntax.
import test from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { parseAst } from 'rolldown/parseAst';

const NEWER = new Set(['ArrowFunctionExpression', 'ClassDeclaration', 'ClassExpression', 'TemplateLiteral', 'TaggedTemplateExpression', 'SpreadElement',
  'RestElement', 'ObjectPattern', 'ArrayPattern', 'AssignmentPattern', 'ForOfStatement', 'AwaitExpression', 'YieldExpression', 'ChainExpression',
  'ImportDeclaration', 'ImportExpression', 'ExportNamedDeclaration', 'ExportDefaultDeclaration', 'ExportAllDeclaration', 'MetaProperty', 'Super']);
const NEWER_OPERATORS = new Set(['??', '**', '**=', '??=', '||=', '&&=']);

/** What in the source is newer than ES5: ["line:column what", …]. */
export function newerThanES5(source) {
  let program;
  try { program = parseAst(source, { lang: 'js', sourceType: 'script' }); } catch (e) { return ['syntax: ' + e.message]; }
  const found = [];
  const at = (node, what) => {
    const before = source.slice(0, node.start).split('\n');
    found.push(`${before.length}:${before[before.length - 1].length + 1} ${what}`);
  };
  const visit = (node) => {
    if (!node || typeof node !== 'object') return;
    if (Array.isArray(node)) { node.forEach(visit); return; }
    if (typeof node.type === 'string') {
      const text = () => source.slice(node.start, node.end);
      if (NEWER.has(node.type)) at(node, node.type);
      else if (node.type === 'VariableDeclaration' && node.kind !== 'var') at(node, node.kind);
      else if (node.type === 'Property' && (node.shorthand || node.method || node.computed)) at(node, 'short, method or computed property');
      else if ((node.type === 'FunctionDeclaration' || node.type === 'FunctionExpression') && (node.async || node.generator)) at(node, 'async or generator function');
      else if (node.type === 'CatchClause' && !node.param) at(node, 'catch without a variable');
      else if (NEWER_OPERATORS.has(node.operator)) at(node, node.operator);
      else if (node.type === 'Literal' && typeof node.value === 'bigint') at(node, 'BigInt');
      else if (node.type === 'Literal' && typeof node.value === 'number' && /^0[bo]/i.test(text())) at(node, 'binary or octal number');
      else if (node.type === 'Literal' && node.regex && /[suyd]/.test(node.regex.flags)) at(node, 'regular expression flag');
    }
    for (const k in node) if (k !== 'type') visit(node[k]);
  };
  visit(program);
  return found;
}

test('the checker knows newer syntax', () => {
  const newer = ['var f = () => 1;', 'let a = 1;', 'const b = 2;', 'var s = `x`;', 'var o = { a };', 'var o = { f() {} };', 'var o = { [k]: 1 };', 'var x = a?.b;',
    'var y = a ?? b;', 'for (var v of list) {}', 'var [p, q] = r;', 'var {p} = r;', 'function f(a = 1) {}', 'function f(...a) {}', 'class A {}', 'var z = [...a];',
    'try {} catch {}', 'async function f() {}', 'function* g() {}', 'var n = 0b11;', 'var p = 2 ** 3;', 'var r = /a/u;', 'var big = 1n;'];
  for (const code of newer) assert.notDeepEqual(newerThanES5(code), [], code);
  assert.deepEqual(newerThanES5('var a = 1, o = { "k": a, f: function (x) { try { return x ? 0x10 : /a/g; } catch (e) { return null; } } }; for (var k in o) {}'), []);
});

test('the portal script is ES5', () => {
  const path = fileURLToPath(new URL('../../internal/xtream/portal/app.js', import.meta.url));
  assert.deepEqual(newerThanES5(readFileSync(path, 'utf8')), []);
});
