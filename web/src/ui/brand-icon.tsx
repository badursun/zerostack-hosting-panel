import cloudflare from '@/assets/brands/cloudflare.svg'
import github from '@/assets/brands/github.svg'
import gitlab from '@/assets/brands/gitlab.svg'
import { cn } from '@/lib/utils'

const icons = { cloudflare, github, gitlab } as const

/** The icon of a service in its own colours, beside its name. It says nothing a reader would miss. */
export function BrandIcon({ name, className }: { name: keyof typeof icons; className?: string }) {
  return <img src={icons[name]} alt="" aria-hidden="true" draggable={false} className={cn('size-4 shrink-0', className)} />
}

export const CloudflareIcon = ({ className }: { className?: string }) => <BrandIcon name="cloudflare" className={className} />
