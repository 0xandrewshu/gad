/** Says that the page stopped following the plans, and why, or else what's wrong with the copy in the plans repo. */
export const Stale = ({ error, copy }: { error?: string; copy?: string }) => (
  <p className="stale" role="status">
    {error ? `Not up to date: ${error}` : copy}
  </p>
)
