import { Button } from './components/Button'
import { submitLabel } from './status'

/** Sends the user's answers to an agent. It's brightly coloured while there's something to send. */
export const SubmitButton = ({ count, disabled, onClick, className }: { count: number; disabled: boolean; onClick: () => void; className?: string }) => (
  <Button variant="submit" className={className} disabled={disabled} onClick={onClick}>
    {submitLabel(count)}
  </Button>
)
