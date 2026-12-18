import { cn } from '@/lib/utils'

/** The ZeroStack icon, the same as public/favicon.svg. Its colours do not follow the theme. */
export function Logo({ className }: { className?: string }) {
  return (
    // The wrapper keeps the size: menu buttons shrink an svg directly inside them.
    <span className={cn('block size-8 shrink-0', className)}>
      <svg viewBox="8 8 112 112" aria-hidden="true" className="size-full">
        <rect x="8" y="8" width="112" height="112" rx="21" fill="#E65D2F" />
        <g fill="#FFFFFF">
          <path d="M24 33L37 20H91L104 33H40V42H62L48 56H24Z" />
          <path d="M27 90L79 38H101L49 90Z" />
          <path d="M104 95L91 108H37L24 95H88V86H66L80 72H104Z" />
        </g>
      </svg>
    </span>
  )
}
