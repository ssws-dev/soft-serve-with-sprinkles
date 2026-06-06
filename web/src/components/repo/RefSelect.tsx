import { useRefs } from '../../lib/queries'

export default function RefSelect({
  repo,
  refName,
  onChange,
}: {
  repo: string
  refName: string
  onChange: (ref: string) => void
}) {
  const refs = useRefs(repo)
  if (!refs.data) return null
  const { branches, tags } = refs.data
  if (branches.length === 0 && tags.length === 0) return null

  return (
    <select
      value={refName}
      onChange={(e) => onChange(e.target.value)}
      className="rounded-lg border border-black/10 bg-white px-3 py-1.5 text-sm text-neutral-700 shadow-sm focus:border-raspberry focus:outline-none"
      aria-label="Select branch or tag"
    >
      {branches.length > 0 && (
        <optgroup label="Branches">
          {branches.map((b) => (
            <option key={b.ref} value={b.name}>
              {b.name}
            </option>
          ))}
        </optgroup>
      )}
      {tags.length > 0 && (
        <optgroup label="Tags">
          {tags.map((t) => (
            <option key={t.ref} value={t.name}>
              {t.name}
            </option>
          ))}
        </optgroup>
      )}
    </select>
  )
}
