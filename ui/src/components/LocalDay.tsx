/** A timestamp's day here, written as created_at is (Swedish dates are YYYY-MM-DD), with its time under it in small text. */
export function LocalDay({ time }: { time: string }) {
  const at = new Date(time)
  return (
    <time dateTime={time} title={at.toLocaleString()}>
      {at.toLocaleDateString('sv')}
      <small className="sub">{at.toLocaleTimeString('sv', { hour: '2-digit', minute: '2-digit' })}</small>
    </time>
  )
}
