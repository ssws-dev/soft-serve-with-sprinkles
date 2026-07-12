import { lazy, StrictMode, Suspense } from 'react'
import { createRoot } from 'react-dom/client'
import { QueryClient, QueryClientProvider } from '@tanstack/react-query'
import { BrowserRouter, Route, Routes } from 'react-router-dom'
import { AuthProvider } from './lib/auth'
import { ThemeProvider } from './lib/theme'
import './index.css'
import Home from './pages/Home'
import NotFound from './pages/NotFound'

// Code-split: the repo view pulls in markdown + the syntax highlighter, which
// the landing/repo-list doesn't need. Loaded on demand when opening a repo.
const RepoView = lazy(() => import('./pages/RepoView'))

const root = document.getElementById('root')
if (!root) throw new Error('missing #root element')

const queryClient = new QueryClient({
  defaultOptions: {
    queries: {
      staleTime: 30_000,
      refetchOnWindowFocus: false,
    },
  },
})

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={queryClient}>
      <ThemeProvider>
        <AuthProvider>
          <BrowserRouter>
            <Suspense
              fallback={<div className="p-10 text-center text-sm text-neutral-400">Loading…</div>}
            >
              <Routes>
                <Route path="/" element={<Home />} />
                <Route path="/r/*" element={<RepoView />} />
                <Route path="*" element={<NotFound />} />
              </Routes>
            </Suspense>
          </BrowserRouter>
        </AuthProvider>
      </ThemeProvider>
    </QueryClientProvider>
  </StrictMode>,
)
