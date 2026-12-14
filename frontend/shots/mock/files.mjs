// The project workspace's files: what the explorer lists and the editor
// opens. Paths are relative to /workspace.

import { ago, days, hours } from './world.mjs'

// Every operator sequence a coding font may draw as a ligature, in code that
// reads like code, with the bare list repeated in the header comment.
const OPERATORS_TS = `// Order filters: small, pure helpers the order history page composes.
//
// Ligature check: every sequence below also appears in real code further down.
//   =>  !==  ===  !=  ==  <=  >=  ->  <-  &&  ||  ??  ?.  |>  ::  ...
//   /* */  //  </div>  <!-- -->  0xFF  1lI|O0o

import type { Order, OrderStatus } from '@/api/orders'

// Flags are packed into one byte on the wire: 0xFF means "every status".
export const ALL_STATUSES = 0xFF
export const STATUS_BITS: Record<OrderStatus, number> = {
  pending: 0x01,
  paid: 0x02,
  shipped: 0x04,
  delivered: 0x08,
  refunded: 0x10,
}

// Easily confused glyphs, as they turn up in order references: 1lI|O0o
const AMBIGUOUS = /[1lI|O0o]/g

/* How a sort direction is written in the URL, and the arrow the column header shows for it. */
export const SORT_ARROWS = { asc: '->', desc: '<-', pipe: '|>', scope: '::', fn: '=>' } as const

export interface OrderFilter {
  statuses?: number
  from?: Date | null
  to?: Date | null
  minTotal?: number
  query?: string
}

type Predicate<T> = (value: T) => boolean

/** Left-to-right composition: \`pipe(a, b)(x)\` is what \`x |> a |> b\` would be. */
export function pipe<T>(...fns: Array<(value: T) => T>): (value: T) => T {
  return (value) => fns.reduce((acc, fn) => fn(acc), value)
}

export function matches(filter: OrderFilter): Predicate<Order> {
  const mask = filter.statuses ?? ALL_STATUSES /* every status */
  const query = filter.query?.trim().toLowerCase() ?? ''

  return (order) => {
    if ((STATUS_BITS[order.status] & mask) === 0) return false
    if (filter.from != null && order.placedAt < filter.from) return false
    if (filter.to != null && order.placedAt >= filter.to) return false
    if (filter.minTotal !== undefined && order.total <= filter.minTotal) return false
    // Loose on purpose: the legacy API sends ids as strings, so 42 == "42".
    if (query !== '' && order.id != query && !order.reference.toLowerCase().includes(query)) return false
    return true
  }
}

export function isEmpty(filter: OrderFilter): boolean {
  return (filter.statuses ?? ALL_STATUSES) === ALL_STATUSES && !filter.from && !filter.to && !filter.query && (filter.minTotal ?? 0) <= 0
}

/** Merges filters: later ones win, but an undefined field never erases an earlier value. */
export function merge(...filters: OrderFilter[]): OrderFilter {
  return filters.reduce<OrderFilter>((acc, f) => ({ ...acc, ...Object.fromEntries(Object.entries(f).filter(([, v]) => v !== undefined)) }), {})
}

// Sort newest first; ties go to the higher id. a -> b is "a before b", b <- a the reverse.
export const byNewest = (a: Order, b: Order): number =>
  b.placedAt.getTime() - a.placedAt.getTime() || (a.id >= b.id ? -1 : 1)

export function describe(filter: OrderFilter, locale = 'en-GB'): string {
  const parts: string[] = []
  const fmt = new Intl.DateTimeFormat(locale, { day: 'numeric', month: 'short' })

  if (filter.from && filter.to) parts.push(\`\${fmt.format(filter.from)} – \${fmt.format(filter.to)}\`)
  else if (filter.from || filter.to) parts.push(filter.from ? \`since \${fmt.format(filter.from)}\` : \`until \${fmt.format(filter.to!)}\`)

  if (filter.minTotal != null && filter.minTotal > 0) parts.push(\`over \${filter.minTotal.toFixed(2)}\`)
  if (filter.query) parts.push(\`matching "\${filter.query}"\`)

  return parts.length > 0 ? parts.join(', ') : 'All orders'
}

/** Renders the badge the list shows above itself. The markup is checked by a snapshot test. */
export function badgeHtml(filter: OrderFilter, count: number): string {
  if (isEmpty(filter)) return '<!-- no filter -->'
  const label = describe(filter).replace(AMBIGUOUS, (ch) => \`<span class="glyph">\${ch}</span>\`)
  return \`<div class="filter-badge" data-count="\${count}">\${label}</div>\`
}

// Array.prototype.includes via the bind operator would read \`statuses::includes(s)\`;
// until then:
export const hasStatus = (statuses: OrderStatus[], s: OrderStatus): boolean => statuses.includes(s)

export function toQuery(filter: OrderFilter): URLSearchParams {
  const params = new URLSearchParams()
  if (filter.statuses !== undefined && filter.statuses !== ALL_STATUSES) params.set('statuses', \`0x\${filter.statuses.toString(16).toUpperCase().padStart(2, '0')}\`)
  if (filter.from) params.set('from', filter.from.toISOString())
  if (filter.to) params.set('to', filter.to.toISOString())
  if (filter.query) params.set('q', filter.query)
  return params
}
`

const ORDERS_TS = `import { ApiError, api } from './client'

export type OrderStatus = 'pending' | 'paid' | 'shipped' | 'delivered' | 'refunded'

export interface Order {
  id: number
  reference: string
  status: OrderStatus
  total: number
  currency: string
  placedAt: Date
}

export interface OrderPage {
  orders: Order[]
  nextCursor: string | null
}

export interface ListOrdersOptions {
  cursor?: string | null
  limit?: number
  status?: OrderStatus
}

export const DEFAULT_LIMIT = 25
export const MAX_LIMIT = 100

/**
 * Lists the signed-in customer's orders, newest first.
 *
 * Without a limit the server answers with every order and no cursor, which
 * the mobile app still relies on until 2.9.
 */
export async function listOrders(options: ListOrdersOptions = {}): Promise<OrderPage> {
  const { cursor = null, limit = DEFAULT_LIMIT, status } = options
  if (limit > MAX_LIMIT) throw new ApiError(400, \`limit must be <= \${MAX_LIMIT}\`)

  const params = new URLSearchParams({ limit: String(limit) })
  if (cursor !== null) params.set('cursor', cursor)
  if (status) params.set('status', status)

  const res = await api.get<{ orders: RawOrder[]; nextCursor?: string | null }>(\`/api/orders?\${params}\`)
  return {
    orders: res.orders.map(parseOrder),
    nextCursor: res.nextCursor ?? null,
  }
}

interface RawOrder extends Omit<Order, 'placedAt'> {
  placedAt: string
}

function parseOrder(raw: RawOrder): Order {
  return { ...raw, placedAt: new Date(raw.placedAt) }
}
`

const ORDERS_TS_OLD = `import { api } from './client'

export type OrderStatus = 'pending' | 'paid' | 'shipped' | 'delivered' | 'refunded'

export interface Order {
  id: number
  reference: string
  status: OrderStatus
  total: number
  currency: string
  placedAt: Date
}

/** Lists every order the signed-in customer has placed, newest first. */
export async function listOrders(status?: OrderStatus): Promise<Order[]> {
  const params = new URLSearchParams()
  if (status) params.set('status', status)

  const res = await api.get<{ orders: RawOrder[] }>(\`/api/orders?\${params}\`)
  return res.orders.map(parseOrder)
}

interface RawOrder extends Omit<Order, 'placedAt'> {
  placedAt: string
}

function parseOrder(raw: RawOrder): Order {
  return { ...raw, placedAt: new Date(raw.placedAt) }
}
`

const USE_PAGINATION_TS = `import { ref, shallowRef, type Ref } from 'vue'

export interface Page<T, C> {
  items: T[]
  nextCursor: C | null
}

export interface Pagination<T> {
  items: Ref<T[]>
  loading: Ref<boolean>
  error: Ref<string>
  exhausted: Ref<boolean>
  loadMore: () => Promise<void>
  reset: () => Promise<void>
}

/** Loads a list a page at a time. \`fetchPage\` is given the cursor of the page to load, null for the first. */
export function usePagination<T, C = string>(fetchPage: (cursor: C | null) => Promise<Page<T, C>>): Pagination<T> {
  const items = shallowRef<T[]>([])
  const loading = ref(false)
  const error = ref('')
  const exhausted = ref(false)
  let cursor: C | null = null
  let generation = 0

  async function loadMore() {
    if (loading.value || exhausted.value) return
    const gen = generation
    loading.value = true
    error.value = ''
    try {
      const page = await fetchPage(cursor)
      if (gen !== generation) return
      items.value = [...items.value, ...page.items]
      cursor = page.nextCursor
      // An empty page with a cursor is legal: a filter can empty one.
      exhausted.value = page.nextCursor === null
    } catch (e) {
      if (gen === generation) error.value = e instanceof Error ? e.message : 'Failed to load'
    } finally {
      if (gen === generation) loading.value = false
    }
  }

  async function reset() {
    generation++
    items.value = []
    cursor = null
    exhausted.value = false
    loading.value = false
    await loadMore()
  }

  return { items, loading, error, exhausted, loadMore, reset }
}
`

const USE_PAGINATION_TS_OLD = `import { ref, type Ref } from 'vue'

export interface Pagination<T> {
  items: Ref<T[]>
  loading: Ref<boolean>
  page: Ref<number>
  loadMore: () => Promise<void>
}

/** Loads a list a page at a time, by page number. */
export function usePagination<T>(fetchPage: (page: number) => Promise<T[]>): Pagination<T> {
  const items = ref<T[]>([]) as Ref<T[]>
  const loading = ref(false)
  const page = ref(0)

  async function loadMore() {
    if (loading.value) return
    loading.value = true
    try {
      const next = await fetchPage(page.value)
      items.value = [...items.value, ...next]
      page.value++
    } finally {
      loading.value = false
    }
  }

  return { items, loading, page, loadMore }
}
`

const ORDER_HISTORY_VUE = `<script setup lang="ts">
import { onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { listOrders, type Order, type OrderStatus } from '@/api/orders'
import { usePagination } from '@/composables/usePagination'
import { formatPrice } from '@/utils/currency'

const status = ref<OrderStatus | ''>('')
const sentinel = ref<HTMLElement | null>(null)

const { items: orders, loading, error, exhausted, loadMore, reset } = usePagination<Order>(async (cursor) => {
  const page = await listOrders({ cursor, status: status.value || undefined })
  return { items: page.orders, nextCursor: page.nextCursor }
})

let observer: IntersectionObserver | null = null

onMounted(async () => {
  await reset()
  observer = new IntersectionObserver((entries) => {
    if (entries.some((e) => e.isIntersecting)) void loadMore()
  }, { rootMargin: '200px' })
  if (sentinel.value) observer.observe(sentinel.value)
})

onBeforeUnmount(() => observer?.disconnect())

watch(status, () => void reset())
</script>

<template>
  <section class="order-history">
    <header class="order-history__head">
      <h2>Your orders</h2>
      <select v-model="status" aria-label="Filter by status">
        <option value="">All</option>
        <option value="paid">Paid</option>
        <option value="shipped">Shipped</option>
        <option value="delivered">Delivered</option>
        <option value="refunded">Refunded</option>
      </select>
    </header>

    <!-- One row per order; the sentinel below asks for the next page. -->
    <ul class="order-list">
      <li v-for="order in orders" :key="order.id" class="order-row">
        <span class="order-ref">{{ order.reference }}</span>
        <span class="order-status" :data-status="order.status">{{ order.status }}</span>
        <span class="order-total">{{ formatPrice(order.total, order.currency) }}</span>
      </li>
    </ul>

    <p v-if="error" class="order-error" role="alert">{{ error }}</p>
    <div v-if="!exhausted" ref="sentinel" class="order-sentinel" :aria-busy="loading"></div>
    <p v-else-if="orders.length === 0" class="order-empty">No orders yet.</p>
  </section>
</template>

<style scoped>
.order-row {
  display: grid;
  grid-template-columns: 1fr auto auto;
  gap: var(--space-3);
  padding: var(--space-2) 0;
  border-bottom: 1px solid var(--border-subtle);
}
</style>
`

const CURRENCY_TS = `const formatters = new Map<string, Intl.NumberFormat>()

/** Formats an amount in minor units (cents, pence, öre) for display. */
export function formatPrice(amount: number, currency: string, locale = navigator.language): string {
  const key = \`\${locale}:\${currency}\`
  let fmt = formatters.get(key)
  if (!fmt) {
    fmt = new Intl.NumberFormat(locale, { style: 'currency', currency })
    formatters.set(key, fmt)
  }
  const digits = fmt.resolvedOptions().maximumFractionDigits ?? 2
  return fmt.format(amount / 10 ** digits)
}
`

const README_MD = `# storefront

The customer-facing shop for Northwind: product pages, the cart, checkout and order history.
Built with **Vue 3**, *TypeScript* and Vite; talks to the \`ledger-api\` for payments.

> **Heads up:** the mobile app shares the orders API. Changes to \`/api/orders\`
> need a note in [\`docs/architecture.md\`](docs/architecture.md) and a week's notice.

## Getting started

1. Install dependencies: \`npm ci\`
2. Start Postgres (devpad gives every workspace its own) and migrate:

   \`\`\`bash
   npm run db:migrate
   npm run db:seed -- --orders 250
   \`\`\`

3. Run the dev server with \`npm run dev\` and open the preview on port **5173**.

## Scripts

| Script | What it does | Typical time |
| --- | --- | ---: |
| \`npm run dev\` | Vite dev server with HMR | — |
| \`npm test\` | Unit and component tests (Vitest) | 4 s |
| \`npm run test:e2e\` | Playwright against a seeded database | 90 s |
| \`npm run lint\` | ESLint and \`vue-tsc --noEmit\` | 25 s |
| \`npm run build\` | Production build into \`dist/\` | 12 s |

## Layout

- \`src/api\` — typed clients, one module per resource
- \`src/components\` — grouped by feature (\`cart/\`, \`checkout/\`)
- \`src/composables\` — shared logic such as \`usePagination\`
- \`src/utils\` — pure helpers; no Vue imports here
- \`tools/seed\` — a small Go program that fills the database

### Conventions

Prices are **always** integers in minor units. Format them with \`formatPrice\`:

\`\`\`ts
import { formatPrice } from '@/utils/currency'

formatPrice(129900, 'SEK', 'sv-SE') // => "1 299,00 kr"
formatPrice(4999, 'USD') !== '$49.99' && console.warn('check your locale')
\`\`\`

Feature flags live in \`src/flags.ts\`. A flag that has been on for two releases
gets removed, ~~not left behind~~.

## Releasing

Releases are cut from \`release\`. See the *release-notes* skill under
\`.devpad/skills/\` for how the changelog is written.

---

Questions? Ask in **#storefront-dev**.
`

const MAIN_GO = `// Command seed fills a development database with customers and orders.
package main

import (
	"context"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"os"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

type order struct {
	CustomerID int64
	Reference  string
	Status     string
	Total      int64 // minor units
	PlacedAt   time.Time
}

var statuses = [...]string{"pending", "paid", "shipped", "delivered", "refunded"}

func main() {
	orders := flag.Int("orders", 250, "orders to create per customer")
	customers := flag.Int("customers", 40, "customers to create")
	flag.Parse()

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	pool, err := pgxpool.New(ctx, os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatalf("connect: %v", err)
	}
	defer pool.Close()

	start := time.Now()
	for c := 1; c <= *customers; c++ {
		if err := seedCustomer(ctx, pool, int64(c), *orders); err != nil {
			log.Fatalf("customer %d: %v", c, err)
		}
	}
	fmt.Printf("Seeded %d orders for %d customers in %s\\n", *orders**customers, *customers, time.Since(start).Round(100*time.Millisecond))
}

func seedCustomer(ctx context.Context, pool *pgxpool.Pool, id int64, n int) error {
	batch := make([]order, 0, n)
	for i := range n {
		batch = append(batch, order{
			CustomerID: id,
			Reference:  fmt.Sprintf("NW-%04d-%05d", id, i),
			Status:     statuses[rand.IntN(len(statuses))],
			Total:      int64(500 + rand.IntN(250_000)),
			PlacedAt:   time.Now().Add(-time.Duration(rand.IntN(730*24)) * time.Hour),
		})
	}

	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin: %w", err)
	}
	defer tx.Rollback(ctx) //nolint:errcheck // a no-op once committed

	for _, o := range batch {
		if _, err := tx.Exec(ctx,
			\`INSERT INTO orders (customer_id, reference, status, total, placed_at) VALUES ($1, $2, $3, $4, $5)\`,
			o.CustomerID, o.Reference, o.Status, o.Total, o.PlacedAt,
		); err != nil {
			return fmt.Errorf("insert %s: %w", o.Reference, err)
		}
	}
	return tx.Commit(ctx)
}
`

const RUN_YML = `# Commands to start and stop from the IDE's Run menu.
configurations:
  dev:
    run: npm run dev -- --host 0.0.0.0
    port: 5173
  test:watch:
    run: npm test -- --watch
  seed:
    run: go run ./tools/seed -orders 250
`

const PIPELINE_YML = `# Runs on main, and on merge requests into it.
jobs:
  lint:
    run: npm ci && npm run lint
    timeout: 5m
  typecheck:
    run: npm ci && npx vue-tsc --noEmit
    timeout: 5m
  test:
    run: |
      npm ci
      npm test -- --reporter=dot
    timeout: 10m
    services: [postgres]
  build:
    run: npm ci && npm run build
    timeout: 10m
`

const PACKAGE_JSON = JSON.stringify(
  {
    name: 'storefront',
    private: true,
    version: '2.8.0',
    type: 'module',
    scripts: { dev: 'vite', build: 'vue-tsc --noEmit && vite build', test: 'vitest run', lint: 'eslint . && vue-tsc --noEmit' },
    dependencies: { pinia: '^3.0.0', vue: '^3.5.13', 'vue-router': '^4.5.0', zod: '^3.24.1' },
    devDependencies: { '@vitejs/plugin-vue': '^5.2.1', typescript: '^5.7.2', vite: '^6.0.3', vitest: '^3.2.4' },
  },
  null,
  2,
) + '\n'

const AGENTS_MD = `# Notes for agents

- Prices are integers in minor units. Never use floats for money.
- \`GET /api/orders\` without \`limit\` must keep its unpaginated response until 2.9.
- Run \`npm test\` before finishing; the pipeline runs lint, typecheck, test and build.
`

/** Text files by path relative to /workspace. */
export const FILE_CONTENT = {
  'src/utils/orderFilters.ts': OPERATORS_TS,
  'src/api/orders.ts': ORDERS_TS,
  'src/composables/usePagination.ts': USE_PAGINATION_TS,
  'src/components/OrderHistory.vue': ORDER_HISTORY_VUE,
  'src/utils/currency.ts': CURRENCY_TS,
  'README.md': README_MD,
  'tools/seed/main.go': MAIN_GO,
  '.devpad/run.yml': RUN_YML,
  '.devpad/pipeline.yml': PIPELINE_YML,
  'package.json': PACKAGE_JSON,
  'AGENTS.md': AGENTS_MD,
}

/** The same files as they were on main, for diffs. */
export const OLD_CONTENT = {
  'src/api/orders.ts': ORDERS_TS_OLD,
  'src/composables/usePagination.ts': USE_PAGINATION_TS_OLD,
  'src/components/OrderHistory.vue': ORDER_HISTORY_VUE.replace("import { usePagination } from '@/composables/usePagination'\n", '').replace(/const \{ items: orders[\s\S]*?\n\}\)\n/, 'const orders = ref<Order[]>([])\nconst loading = ref(false)\n'),
  'src/utils/orderFilters.ts': OPERATORS_TS.replace(/\/\*\* Merges filters[\s\S]*?\n\}\n\n/, '').replace('at most', 'at  most'),
  'README.md': README_MD.replace('| `npm run test:e2e` | Playwright against a seeded database | 90 s |\n', ''),
}

// The tree: directories end with "/". Order is the explorer's own.
const TREE = [
  '.devpad/',
  '.devpad/skills/',
  '.devpad/skills/release-notes/',
  '.devpad/skills/release-notes/SKILL.md',
  '.devpad/pipeline.yml',
  '.devpad/run.yml',
  'docs/',
  'docs/architecture.md',
  'docs/checkout-flow.md',
  'public/',
  'public/favicon.svg',
  'public/robots.txt',
  'src/',
  'src/api/',
  'src/api/client.ts',
  'src/api/orders.ts',
  'src/api/products.ts',
  'src/components/',
  'src/components/cart/',
  'src/components/cart/CartBadge.vue',
  'src/components/cart/CartDrawer.vue',
  'src/components/checkout/',
  'src/components/checkout/CheckoutForm.vue',
  'src/components/checkout/PaymentStep.vue',
  'src/components/checkout/validation.ts',
  'src/components/OrderHistory.vue',
  'src/components/ProductCard.vue',
  'src/composables/',
  'src/composables/usePagination.ts',
  'src/composables/usePagination.spec.ts',
  'src/stores/',
  'src/stores/cart.ts',
  'src/utils/',
  'src/utils/currency.ts',
  'src/utils/currency.spec.ts',
  'src/utils/orderFilters.ts',
  'src/App.vue',
  'src/flags.ts',
  'src/main.ts',
  'tools/',
  'tools/seed/',
  'tools/seed/main.go',
  '.gitignore',
  'AGENTS.md',
  'README.md',
  'eslint.config.js',
  'go.mod',
  'index.html',
  'package-lock.json',
  'package.json',
  'tsconfig.json',
  'vite.config.ts',
]

/** The entries of a directory given as an absolute path under /workspace. */
export function listDirectory(absPath) {
  const rel = absPath.replace(/^\/workspace\/?/, '').replace(/\/$/, '')
  const prefix = rel === '' ? '' : rel + '/'
  const entries = []
  for (const item of TREE) {
    if (!item.startsWith(prefix)) continue
    const rest = item.slice(prefix.length)
    if (rest === '') continue
    const isDir = rest.endsWith('/')
    const name = isDir ? rest.slice(0, -1) : rest
    if (name.includes('/')) continue
    const path = `/workspace/${prefix}${name}`
    const content = FILE_CONTENT[`${prefix}${name}`]
    entries.push({
      name,
      path,
      type: isDir ? 'directory' : 'file',
      size: isDir ? 4096 : content ? content.length : 900 + name.length * 137,
      modTime: ago(isDir ? days(2) : hours(1 + (name.length % 7) * 5)),
    })
  }
  // Directories first, then files, each by name, as the agent lists them.
  entries.sort((a, b) => (a.type === b.type ? a.name.localeCompare(b.name) : a.type === 'directory' ? -1 : 1))
  return entries
}

/** A file's text given its absolute path, or null when the mock has none. */
export function readFile(absPath) {
  const rel = absPath.replace(/^\/workspace\//, '')
  if (rel in FILE_CONTENT) return FILE_CONTENT[rel]
  if (TREE.includes(rel)) return `// ${rel}\n`
  return null
}
