import { useEffect, useState } from 'react';
import { ChevronLeft, ChevronRight, Plus } from 'lucide-react';
import { api, type CalendarEvent, type ApprovalItem } from '../api';
import { hue } from '../skin';
import { Queue, Sheet, tone, useAction, useResource } from './shared';

const shift = (date: Date, days: number) =>
  new Date(date.getFullYear(), date.getMonth(), date.getDate() + days);
const monday = (d: Date) => shift(d, -((d.getDay() + 6) % 7));
const same = (a: Date, b: Date) => a.toDateString() === b.toDateString();
const time = (iso: string) =>
  new Date(iso).toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' });
const views = ['Month', 'Week', 'Agenda'] as const;
function overlaps(e: CalendarEvent, first: Date, end: Date) {
  return new Date(e.start_iso) < end && new Date(e.end_iso) > first;
}

function AddEvent({ date, close, created }: { date: Date; close: () => void; created: (d: Date) => void }) {
  const day = [
    date.getFullYear(),
    String(date.getMonth() + 1).padStart(2, '0'),
    String(date.getDate()).padStart(2, '0'),
  ].join('-');
  const { run, busy, error } = useAction();
  return (
    <Sheet title="Add event" close={close}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const form = new FormData(e.currentTarget);
          run(async () => {
            const start = new Date(String(form.get('start'))),
              end = new Date(String(form.get('end')));
            if (!(end > start)) throw new Error('End must be after start.');
            await api.addEvent({
              title: String(form.get('title')),
              location: String(form.get('location')),
              description: String(form.get('description')),
              start_iso: start.toISOString(),
              end_iso: end.toISOString(),
            });
            created(start);
          });
        }}
      >
        <label>
          Title
          <input required name="title" />
        </label>
        <label>
          Starts
          <input name="start" type="datetime-local" required defaultValue={day + 'T09:00'} />
        </label>
        <label>
          Ends
          <input name="end" type="datetime-local" required defaultValue={day + 'T10:00'} />
        </label>
        <label>
          Location
          <input name="location" />
        </label>
        <label>
          Notes
          <textarea name="description" />
        </label>
        {error}
        <button className="act-primary" disabled={busy}>
          Save event
        </button>
      </form>
    </Sheet>
  );
}

export function Calendar({
  initial,
  eventId,
  items,
  rev,
  refresh,
}: {
  initial?: string;
  eventId?: string;
  items: ApprovalItem[];
  rev: number;
  refresh: () => void;
}) {
  const [cursor, setDate] = useState(
    initial && Number.isFinite(Date.parse(initial)) ? new Date(initial) : new Date(),
  );
  const [view, setView] = useState<(typeof views)[number]>('Month');
  const [adding, add] = useState(false);
  const [detail, show] = useState<CalendarEvent>();
  const [pending, setPending] = useState(eventId);
  const month = (delta: number) => new Date(cursor.getFullYear(), cursor.getMonth() + delta, 1);
  const week = view === 'Week';
  const first = week ? monday(cursor) : monday(month(0));
  const days = Array.from({ length: week ? 7 : 42 }, (_, i) => shift(first, i));
  const from = view === 'Agenda' ? month(0) : first;
  const to = view === 'Agenda' ? month(1) : shift(first, days.length);
  const { data, error } = useResource(
    from.toISOString() + to.toISOString(),
    (signal) => api.events(from, to, signal),
    rev,
  );
  const events = data?.events ?? [];
  useEffect(() => {
    if (!pending) return;
    const match = data?.events.find((e) => e.id === pending);
    if (match) {
      show(match);
      setPending(undefined);
    }
  }, [data, pending]);
  const onDay = (day: Date) => events.filter((e) => overlaps(e, shift(day, 0), shift(day, 1)));
  const agenda = events.filter((e) => overlaps(e, month(0), month(1)));
  const move = (delta: number) => setDate(week ? shift(cursor, delta * 7) : month(delta));
  const event = (e: CalendarEvent, full = false) => (
    <button className="event" style={tone(hue(events.indexOf(e)))} key={e.id} onClick={() => show(e)}>
      <span>
        {full ? new Date(e.start_iso).toLocaleDateString() + ' · ' : ''}
        {time(e.start_iso)}
      </span>{' '}
      {e.title}
      {full && e.location && <small className="clip">{e.location}</small>}
    </button>
  );
  return (
    <>
      <div className="bar row wrap">
        <h1>{cursor.toLocaleDateString(undefined, { month: 'long', year: 'numeric' })}</h1>
        <button aria-label="Previous" onClick={() => move(-1)}>
          <ChevronLeft />
        </button>
        <button className="act-secondary" onClick={() => setDate(new Date())}>
          Today
        </button>
        <button aria-label="Next" onClick={() => move(1)}>
          <ChevronRight />
        </button>
        <div className="row">
          {views.map((v) => (
            <button key={v} className={view === v ? 'active' : ''} onClick={() => setView(v)}>
              {v}
            </button>
          ))}
        </div>
        <button className="act-primary end" disabled={!!error} onClick={() => add(true)}>
          <Plus />
          Add event
        </button>
      </div>
      {pending && data && <p role="status">Linked event not found in this date range.</p>}
      <div className="cal grow scroll">
        <div className="card scroll">
          {error ? (
            <div className="pad">
              <p>Calendar is offline. Check that the calendar module is running.</p>
              <button className="act-secondary" onClick={refresh}>
                Retry
              </button>
            </div>
          ) : !data ? (
            <p className="pad">Loading calendar…</p>
          ) : view === 'Agenda' ? (
            <div className="schedule">
              {agenda.length ? agenda.map((e) => event(e, true)) : <p>No events this month.</p>}
            </div>
          ) : (
            <div className="calendarGrid">
              <div className="weekdays label">
                {['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun'].map((d) => (
                  <span key={d}>{d}</span>
                ))}
              </div>
              <div className={'days ' + (week ? 'week' : '')}>
                {days.map((d) => (
                  <div
                    key={d.toISOString()}
                    className={
                      'day ' +
                      (same(d, cursor) ? 'chosen ' : '') +
                      (d.getMonth() !== cursor.getMonth() ? 'dim' : '')
                    }
                  >
                    <button
                      className={same(d, new Date()) ? 'active' : ''}
                      aria-label={d.toDateString()}
                      onClick={() => setDate(d)}
                    >
                      {d.getDate()}
                    </button>
                    {onDay(d).map((e) => event(e))}
                  </div>
                ))}
              </div>
            </div>
          )}
        </div>
        <aside className="scroll">
          <div className="card schedule">
            <h2>
              {cursor.toLocaleDateString(undefined, { weekday: 'long', month: 'short', day: 'numeric' })}
            </h2>
            {onDay(cursor).map((e) => event(e, true))}
            {!onDay(cursor).length && <p>{data ? 'No events scheduled.' : 'Schedule unavailable.'}</p>}
          </div>
          <Queue
            title="Appointments"
            items={items.filter(
              (a) =>
                a.module_id === 'core.calendar' ||
                a.action_type.startsWith('calendar.') ||
                a.action_type.includes('appointment'),
            )}
            refresh={refresh}
          />
        </aside>
      </div>
      {adding && (
        <AddEvent
          date={cursor}
          close={() => add(false)}
          created={(d) => {
            setDate(d);
            add(false);
            refresh();
          }}
        />
      )}
      {detail && (
        <Sheet title={detail.title} close={() => show(undefined)}>
          <p>
            {new Date(detail.start_iso).toLocaleString()} – {new Date(detail.end_iso).toLocaleString()}
          </p>
          <b>{detail.location}</b>
          <p>{detail.description}</p>
        </Sheet>
      )}
    </>
  );
}
