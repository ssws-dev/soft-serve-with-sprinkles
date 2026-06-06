import { Link } from 'react-router-dom'

export default function NotFound() {
  return (
    <div className="flex min-h-full flex-col items-center justify-center bg-linear-to-b from-cream to-vanilla px-6 text-center">
      <img src="/sprinkles.svg" alt="" className="h-14 w-14 opacity-80" />
      <p className="mt-6 font-mono text-sm font-medium text-raspberry">404</p>
      <h1 className="mt-2 text-3xl font-bold tracking-tight text-neutral-900">
        This scoop melted.
      </h1>
      <p className="mt-3 max-w-md text-neutral-500">
        We couldn&apos;t find that page. It may have been moved, or it never existed.
      </p>
      <Link
        to="/"
        className="mt-8 inline-flex items-center gap-2 rounded-full bg-neutral-900 px-5 py-2.5 text-sm font-medium text-white transition hover:bg-neutral-700"
      >
        ← Back to the parlor
      </Link>
    </div>
  )
}
