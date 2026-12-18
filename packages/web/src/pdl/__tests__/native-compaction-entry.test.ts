import { readFileSync } from 'node:fs';
import path from 'node:path';
import vm from 'node:vm';
import ts from 'typescript';
import { expect, it } from 'vitest';
import { defaultThemePdl } from './builtin-theme';

// The workbench's native compaction entry is a row action, a guard and a result line; none of them is a component.
const THEME_DIR = path.resolve(process.cwd(), 'public/pdl/themes/default');
const readJson = (file: string) => JSON.parse(readFileSync(path.join(THEME_DIR, file), 'utf8')) as any;

function compressGuard(): (ctx: Record<string, unknown>) => string {
  const source = ts.createSourceFile(
    'project.js',
    readFileSync(path.resolve(process.cwd(), 'public/pdl-app/project.js'), 'utf8'),
    ts.ScriptTarget.Latest,
    true,
  );
  let body: string | undefined;
  const visit = (node: ts.Node) => {
    if (
      ts.isBinaryExpression(node) &&
      ts.isElementAccessExpression(node.left) &&
      node.left.argumentExpression.getText(source) === "'session.compress'" &&
      ts.isFunctionExpression(node.right)
    )
      body = node.right.getText(source);
    ts.forEachChild(node, visit);
  };
  visit(source);
  if (!body) throw new Error('session.compress guard is not registered');
  return vm.runInNewContext(`(${body})`, {});
}

it('the compress row action is gated by capability, native session and run state', () => {
  const pdl = defaultThemePdl() as any;
  const action = pdl.slots['ws.exec.cat'].kids.find((kid: { id: string }) => kid.id === 'sess.compress');
  expect(action.open).toEqual({ action: 'stCompress' });
  expect(action.need).toBe('cur');
  expect(action.guard).toEqual(['session.compress']);
  expect(Object.keys(action.why.map)).toEqual(['notCli', 'busy', 'unsupported', 'unknown']);

  const guard = compressGuard();
  expect(guard({ cli: 'native-1', nativeCompact: true, running: false })).toBe('');
  expect(guard({ cli: 'native-1', nativeCompact: true, running: true })).toBe('busy');
  expect(guard({ cli: null, nativeCompact: true, running: false })).toBe('notCli');
  expect(guard({ cli: 'native-1', nativeCompact: false, running: false })).toBe('unsupported');
  // An unconfirmed capability is not support evidence, even while the member runs.
  expect(guard({ cli: 'native-1', nativeCompact: null, running: true })).toBe('unknown');
  expect(guard({ cli: 'native-1', running: true })).toBe('unknown');

  const copy: Record<string, string | undefined> = {};
  for (const lang of ['zh', 'en']) {
    const pack = readJson(`i18n/${lang}/settings.json`);
    for (const reason of Object.keys(action.why.map))
      copy[`${lang}:${reason}`] = action.why.map[reason]
        .replace(/^t:/, '')
        .split('.')
        .reduce(
          (node: unknown, key: string) => (node as Record<string, unknown> | undefined)?.[key],
          pack,
        );
  }
  expect(Object.values(copy).every(Boolean)).toBe(true);
});

it('the member row offers the guard the capability and shows the result for the same session', () => {
  const pdl = defaultThemePdl() as any;
  const item = pdl.frags.EXEC_MEMBER_ITEM;
  expect(item.actsCtx).toMatchObject({
    cli: '@session.cli',
    running: '@running',
    nativeCompact: '@nativeCompact',
  });
  const texts: string[] = JSON.stringify(item.sub).match(/t:[\w.]+/g) ?? [];
  expect(texts.sort()).toEqual(
    [
      't:wsSessions.compression.notNeeded',
      't:wsSessions.compression.observed',
      't:wsSessions.compression.usageUnavailable',
    ].sort(),
  );
  for (const lang of ['zh', 'en']) {
    const compression = readJson(`i18n/${lang}/workspace.json`).wsSessions.compression;
    for (const key of ['observed', 'notNeeded', 'usageUnavailable'])
      expect(compression[key], `${lang} ${key}`).toEqual(expect.any(String));
  }
});
