import test from 'node:test';
import assert from 'node:assert/strict';
import { api } from './src/api.ts';

test('calendar requests are bounded and use ISO instants', async () => {
  let url;
  global.fetch = async (path) => {
    url = new URL(path, 'https://core');
    return Response.json({ events: [] });
  };
  const from = new Date('2026-03-28T23:00Z'),
    to = new Date('2026-03-29T22:00Z');
  await api.events(from, to);
  assert.equal(url.searchParams.get('from'), from.toISOString());
  assert.equal(url.searchParams.get('to'), to.toISOString());
});

test('unauthorized responses expire the workspace even without JSON', async () => {
  global.window = new EventTarget();
  let expired = false;
  window.addEventListener('session-expired', () => {
    expired = true;
  });
  global.fetch = async () => new Response('', { status: 401 });
  await assert.rejects(api.mail.listAccounts());
  assert.ok(expired);
});

test('bursts coalesce independently and malformed frames do nothing', async (t) => {
  const { liveUpdates } = await import('./src/client.ts');
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const calls = [];
  const updates = liveUpdates((domain) => calls.push(domain));
  for (const event of [
    'mail.received',
    'mail.enriched',
    'approvals.created',
    'module.lifecycle',
    'notify.push',
  ])
    updates.receive(JSON.stringify({ event }));
  for (const frame of ['bad', 'null', '{"event":1}']) updates.receive(frame);
  t.mock.timers.tick(299);
  assert.deepEqual(calls, []);
  t.mock.timers.tick(1);
  assert.deepEqual(calls, ['mail', 'approvals', 'manifest']);
  updates.receive('{"event":"mail.received"}');
  updates.dispose();
  t.mock.timers.tick(300);
  assert.equal(calls.length, 3);
});

test('direct pages and standardized search links select the requested item', async () => {
  const { pageFor, searchTarget } = await import('./src/client.ts');
  assert.deepEqual(['/', '/calendar', '/mail', '/modules', '/approvals'].map(pageFor), [
    'Core',
    'Calendar',
    'Mail',
    'Modules',
    'Approvals',
  ]);
  const hit = { item_id: 'wrong', module_id: 'other', timestamp: '2027-01-02T10:00:00Z' };
  assert.deepEqual(searchTarget({ ...hit, deep_link: 'homecore://calendar/event/evt-1' }), {
    page: 'Calendar',
    id: 'evt-1',
    date: hit.timestamp,
  });
  assert.equal(searchTarget({ ...hit, deep_link: 'homecore://mail/msg/123' }).id, '123');
  assert.equal(searchTarget({ ...hit, deep_link: 'homecore://mail/msg/../123' }).page, 'Core');
});

test('reply all excludes the receiving account and duplicates across To and Cc', async () => {
  const { replyRecipients } = await import('./src/client.ts');
  const message = {
    account_email: 'me@test',
    from_addr: 'sender@test',
    to_addrs: ['ME@test', 'a@test'],
    cc_addrs: ['A@test', 'b@test', 'sender@test'],
  };
  assert.deepEqual(replyRecipients(message, true), { to: ['sender@test', 'a@test'], cc: ['b@test'] });
  assert.deepEqual(replyRecipients(message, false), { to: ['sender@test'], cc: [] });
});

test('unknown analysis providers are never identified as local', async () => {
  const { providerLabel } = await import('./src/client.ts');
  assert.equal(providerLabel(), 'LLM Sorter');
  assert.equal(providerLabel('openai'), 'OpenAI (Cloud)');
  assert.equal(providerLabel('ollama'), 'Ollama (Local)');
});

test('low contrast outlines use the skin’s accessible text token', async () => {
  const { controlBorder } = await import('./src/skin.ts');
  assert.equal(controlBorder('#7c9488', '#425c54', ['#eef2ed', '#ffffff']), '#425c54');
  assert.equal(controlBorder('#637d7d', '#a5b7b1', ['#0c1316']), '#637d7d');
});
