import { Button } from './Button'
import { Dialog } from './Dialog'

/** A text to select and copy by hand, when the browser won't copy it. */
export const CopyDialog = ({ text, close }: { text: string; close: () => void }) => (
  <Dialog className="ask" title="Copy this text" close={close}>
    <p>Your browser didn’t allow copying. Select this and copy it:</p>
    <pre className="cmd" tabIndex={0}>
      {text}
    </pre>
    <div className="actions">
      <Button onClick={close}>Close</Button>
    </div>
  </Dialog>
)
