/** A settings section: title and description in the start column, content beside them on wide
 * screens; sections are separated by space and a hairline, never boxed in a card. */
export function SettingsCard({ title, description, action, children }: { title: string; description?: string; action?: React.ReactNode; children: React.ReactNode }) {
  return (
    <section
      data-slot="settings-card"
      className="grid min-w-0 grid-cols-[minmax(0,1fr)] gap-4 border-b pb-6 last:border-b-0 last:pb-0 lg:grid-cols-[minmax(0,13rem)_minmax(0,1fr)] lg:gap-8"
    >
      <div className="grid min-w-0 content-start gap-1.5">
        <h2 className="min-w-0 text-sm font-semibold tracking-tight [overflow-wrap:anywhere]">{title}</h2>
        {description && <p className="text-muted-foreground min-w-0 text-sm [overflow-wrap:anywhere]">{description}</p>}
        {action && <div className="min-w-0 pt-2">{action}</div>}
      </div>
      <div className="min-w-0">{children}</div>
    </section>
  )
}
