// The Jujutsu change a commit belongs to. A change keeps its ID when the
// commit is rewritten, so this names the piece of work and the commit ID next
// to it names one version of it. Shown only for commits made with jj.
export function ChangeId({ id }: { id?: string }) {
  if (!id) return null
  return (
    <code
      title={`Jujutsu change ${id}`}
      aria-label={`jj change ${id}`}
      className="rounded border border-neutral-200 px-1.5 py-0.5 text-xs text-neutral-500"
    >
      {id.slice(0, 8)}
    </code>
  )
}
