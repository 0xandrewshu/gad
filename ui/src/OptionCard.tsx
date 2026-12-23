import { useId, type ReactNode } from 'react'
import { Textarea } from './components/Field'

/** An option's card: a click on it picks it, and the picked one holds the box for the answer's text (answer). */
export const OptionCard = ({ name, checked, disabled, onPick, answer, children }: {
  name: string
  checked: boolean
  disabled?: boolean
  onPick: () => void
  answer?: ReactNode
  children: ReactNode
}) => (
  <div className="option">
    <label>
      <input type="radio" name={name} checked={checked} disabled={disabled} onChange={onPick} />
      {children}
    </label>
    {checked && answer}
  </div>
)

/** The text that goes with an answer, with the buttons that save it. It isn't a comment: those have their own box. */
export function AnswerBox({ label = 'Details for your answer', value, onChange, placeholder, readOnly, status, children }: {
  label?: string
  value: string
  onChange: (text: string) => void
  placeholder: string
  readOnly?: boolean
  status?: string
  children: ReactNode // the buttons
}) {
  const id = useId()
  return (
    <div className="option-answer">
      <label htmlFor={id}>{label}</label>
      <Textarea className="min-h-[3.5rem]" id={id} value={value} readOnly={readOnly} placeholder={placeholder} onChange={(e) => onChange(e.target.value)} />
      <div className="actions">
        {children}
        <span className="soft" role="status">
          {status}
        </span>
      </div>
    </div>
  )
}
