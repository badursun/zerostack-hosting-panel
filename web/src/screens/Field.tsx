import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'

type FieldProps = React.ComponentProps<typeof Input> & { label: string; hint?: string }

export function Field({ label, hint, id, ...props }: FieldProps) {
  const hintId = hint ? `${id}-hint` : undefined
  return (
    <div className="grid gap-1.5">
      <Label htmlFor={id}>{label}</Label>
      <Input id={id} aria-describedby={hintId} {...props} />
      {hint && (
        <p id={hintId} className="text-muted-foreground text-xs">
          {hint}
        </p>
      )}
    </div>
  )
}
