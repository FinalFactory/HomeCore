import { useCallback, useEffect, useRef, useState } from 'react';
import { PlugZap, RotateCw, Settings } from 'lucide-react';
import { skinMessage } from '../skin';

interface Props {
  /** A validated `/m/<module-id>/…` URL. Core proxies it to the module. */
  src: string;
  title: string;
  /** Core's health check for the module. An unhealthy module is not framed. */
  healthy?: boolean;
  /** Re-checks the module (refreshes the manifest). */
  retry: () => void;
  /** Opens Modules & Store. Only passed for admins. */
  manage?: () => void;
}

/**
 * A module's own UI, mounted edge to edge inside Core's shell.
 *
 * Skin bridge: the frame receives `{ type: 'homecore:skin', scheme, vars }` on
 * load, whenever the active skin or scheme changes, and whenever it asks with
 * `{ type: 'homecore:request-skin' }`. `vars` maps CSS custom property names
 * to resolved values, so a module can style itself with Core's tokens.
 */
export function ModuleFrame({ src, title, healthy = true, retry, manage }: Props) {
  const frame = useRef<HTMLIFrameElement>(null);
  const [loading, setLoading] = useState(true);
  const [failure, setFailure] = useState('');
  const [attempt, setAttempt] = useState(0);

  const sendSkin = useCallback(() => {
    frame.current?.contentWindow?.postMessage(skinMessage(), window.location.origin);
  }, []);

  useEffect(() => {
    const onMessage = (event: MessageEvent) => {
      // Only the framed module, and only while it is still on Core's origin.
      if (event.source !== frame.current?.contentWindow || event.origin !== window.location.origin) return;
      if (event.data?.type === 'homecore:request-skin') sendSkin();
    };
    const onWsEvent = (event: Event) => {
      const name = (event as CustomEvent<string>).detail;
      if (typeof name === 'string') {
        frame.current?.contentWindow?.postMessage({ type: 'homecore:event', event: name }, window.location.origin);
      }
    };
    window.addEventListener('message', onMessage);
    window.addEventListener('homecore:ws-event', onWsEvent);
    // applySkin writes the tokens and layout attributes onto <html>.
    let scheduled = 0;
    const observer = new MutationObserver(() => {
      cancelAnimationFrame(scheduled);
      scheduled = requestAnimationFrame(sendSkin);
    });
    observer.observe(document.documentElement, { attributes: true });
    return () => {
      window.removeEventListener('message', onMessage);
      window.removeEventListener('homecore:ws-event', onWsEvent);
      observer.disconnect();
      cancelAnimationFrame(scheduled);
    };
  }, [sendSkin]);

  function loaded() {
    // Core's proxy answers a missing, stopped or unapproved module with a JSON
    // error. Show that as a fallback rather than as raw JSON inside the shell.
    let problem = '';
    try {
      const page = frame.current?.contentDocument;
      if (page?.contentType === 'application/json') {
        problem = 'The module did not return a page.';
        const reply: unknown = JSON.parse(page.body?.textContent ?? '');
        if (reply && typeof reply === 'object' && typeof (reply as { error?: unknown }).error === 'string')
          problem = (reply as { error: string }).error;
      }
    } catch {
      /* unreadable or malformed reply: keep the generic message, or none for an opaque frame */
    }
    setFailure(problem);
    setLoading(false);
    if (!problem) sendSkin();
  }

  if (!healthy || failure)
    return (
      <div className="frameHost">
        <div className="frameFallback" role="alert">
          <span className="ico tone-warning">
            <PlugZap />
          </span>
          <h2>{title} isn’t responding</h2>
          <p>
            {failure
              ? failure.charAt(0).toUpperCase() + failure.slice(1) + '.'
              : 'Core can’t reach this module right now. It may still be starting, or it has stopped.'}
          </p>
          <div className="tools">
            <button
              className="act-primary"
              onClick={() => {
                setFailure('');
                setLoading(true);
                setAttempt((n) => n + 1);
                retry();
              }}
            >
              <RotateCw />
              Try again
            </button>
            {manage && (
              <button className="act-secondary" onClick={manage}>
                <Settings />
                Modules &amp; Store
              </button>
            )}
          </div>
        </div>
      </div>
    );

  return (
    <div className="frameHost" aria-busy={loading}>
      {loading && (
        <div className="frameSkeleton" aria-hidden="true">
          <i />
          <i />
          <i />
          <i />
        </div>
      )}
      <iframe key={attempt} ref={frame} className="moduleFrame" title={title} src={src} onLoad={loaded} />
    </div>
  );
}
