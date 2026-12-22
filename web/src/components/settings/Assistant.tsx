import { useEffect, useState } from 'react';
import { KeyRound, Sparkles } from 'lucide-react';
import { assistant, providerIDs, providers, type Provider, type Settings } from '../../assistant';
import { errorText, Notice } from '../shared';

export function AssistantSettings() {
  const [cfg, set] = useState<Settings>();
  const [keys, setKeys] = useState<Partial<Record<Provider, string | null>>>({});
  const [busy, setBusy] = useState(false);
  const [error, fail] = useState('');
  const [saved, mark] = useState(false);
  useEffect(() => {
    assistant
      .settings()
      .then(set)
      .catch((e) => fail(errorText(e)));
  }, []);
  if (!cfg) return error ? <Notice tone="danger">{error}</Notice> : <small>Loading…</small>;
  return (
    <form
      className="card aiSettings"
      onChange={() => mark(false)}
      onSubmit={async (e) => {
        e.preventDefault();
        fail('');
        setBusy(true);
        try {
          set(await assistant.save(cfg, keys));
          setKeys({});
          mark(true);
          window.dispatchEvent(new Event('homecore:assistant-settings'));
        } catch (e) {
          fail(errorText(e));
        } finally {
          setBusy(false);
        }
      }}
    >
      <div className="cardHead">
        <span className="ico">
          <Sparkles />
        </span>
        <div>
          <h2>Chat defaults</h2>
          <small>New conversations use these defaults. Existing chats keep their provider and model.</small>
        </div>
      </div>
      <fieldset disabled={busy}>
        <label>
          Provider
          <select
            value={cfg.provider}
            onChange={(e) => {
              const provider = e.target.value as Provider;
              set({ ...cfg, provider, model: providers[provider].model });
            }}
          >
            {providerIDs.map((id) => (
              <option value={id} key={id}>
                {providers[id].label}
              </option>
            ))}
          </select>
        </label>
        <label>
          Model
          <input required value={cfg.model} onChange={(e) => set({ ...cfg, model: e.target.value })} />
        </label>
        <label>
          Custom OpenAI-compatible base URL
          <input
            type="url"
            required={cfg.provider === 'openai_compat'}
            placeholder="https://example.org/v1"
            value={cfg.base_url}
            onChange={(e) => set({ ...cfg, base_url: e.target.value })}
          />
        </label>
        <small>Changing the custom URL clears its saved key. Use HTTPS for remote providers.</small>
        <label className="row">
          <input
            type="checkbox"
            checked={cfg.require_approval_for_metadata}
            onChange={(e) => set({ ...cfg, require_approval_for_metadata: e.target.checked })}
          />
          Require approval for metadata such as mail subjects and calendar titles
        </label>
        <h3 className="row">
          <KeyRound /> API keys
        </h3>
        <small>Core encrypts keys in the vault. Leave a field blank to keep its key.</small>
        {providerIDs.map((id) => (
          <div className="row" key={id}>
            <label className="grow">
              {providers[id].label}{' '}
              {cfg.configured?.[id] && <small>{keys[id] === null ? 'Will clear' : 'Configured'}</small>}
              <input
                type="password"
                autoComplete="new-password"
                value={keys[id] ?? ''}
                placeholder="New API key"
                onChange={(e) => setKeys({ ...keys, [id]: e.target.value || undefined })}
              />
            </label>
            {cfg.configured?.[id] && (
              <button
                type="button"
                className="act-secondary"
                onClick={() => setKeys({ ...keys, [id]: keys[id] === null ? undefined : null })}
              >
                {keys[id] === null ? 'Undo' : 'Clear'}
              </button>
            )}
          </div>
        ))}
        {error && <Notice tone="danger">{error}</Notice>}
        <div className="row">
          <button className="act-primary">Save settings</button>
          {saved && <small role="status">Saved</small>}
        </div>
      </fieldset>
    </form>
  );
}
