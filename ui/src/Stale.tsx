/** Says that the page stopped following the plans, and why. */
export const Stale = ({ error }: { error?: string }) => (
  <p className="stale" role="status">
    {error && `Not up to date: ${error}`}
  </p>
)
