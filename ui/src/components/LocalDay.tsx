// Made once: toLocaleDateString and the like make a formatter on each call, and a long list calls them hundreds of times.
const day = new Intl.DateTimeFormat('sv')
const minute = new Intl.DateTimeFormat('sv', { hour: '2-digit', minute: '2-digit' })
const full = new Intl.DateTimeFormat(undefined, { year: 'numeric', month: 'numeric', day: 'numeric', hour: 'numeric', minute: 'numeric', second: 'numeric' })

/** A timestamp's day here, written as created_at is (Swedish dates are YYYY-MM-DD), with its time under it in small text. */
export function LocalDay({ time }: { time: string }) {
  const at = new Date(time)
  // A formatter throws on a time it can't read, which would blank the page.
  if (Number.isNaN(at.getTime())) return <time>{time}</time>
  return (
    <time dateTime={time} title={full.format(at)}>
      {day.format(at)}
      <small className="sub">{minute.format(at)}</small>
    </time>
  )
}
