import { Menu } from '@base-ui/react/menu'
import type { LucideIcon } from 'lucide-react'
import type { ComponentProps, ReactNode } from 'react'

/** An option of a menu in solid green (.menu.solid): an icon, its name, and a line on what it does. */
export const MenuOption = ({ icon: Icon, label, hint, ...item }: { icon: LucideIcon; label: ReactNode; hint: string } & Omit<ComponentProps<typeof Menu.Item>, 'children' | 'label'>) => (
  <Menu.Item {...item}>
    <Icon />
    <span className="menu-text">
      <span className="menu-label">{label}</span>
      <span className="soft">{hint}</span>
    </span>
  </Menu.Item>
)
