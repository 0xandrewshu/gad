import { StrictMode } from 'react'
import { createRoot } from 'react-dom/client'
import { Plans } from './Plans'

createRoot(document.getElementById('root')!).render(
  <StrictMode>
    <Plans />
  </StrictMode>,
)
