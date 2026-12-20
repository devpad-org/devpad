<script setup lang="ts">
import { RouterView, RouterLink } from 'vue-router'
import { useRouter, useRoute } from 'vue-router'
import { computed, onUnmounted, ref, watch } from 'vue'
import { useAuthStore } from '@/stores/auth'
import { useAttentionStore } from '@/stores/attention'
import { useToastStore } from '@/stores/toasts'
import InboxPopover from '@/components/inbox/InboxPopover.vue'
import ToastHost from '@/components/ToastHost.vue'
import { syncThemeFromAccount } from '@/theme/account'
import { prefetchWhenIdle, viewLoading } from '@/router/lazyView'
import { ideView } from '@/router/views'

const auth = useAuthStore()
const router = useRouter()
const route = useRoute()

const attention = useAttentionStore()
const toasts = useToastStore()

const hideChrome = computed(() => route.meta.hideChrome === true)

// The header, and the IDE's title bar where the header is hidden, show how
// many agents are waiting for the user. Signing in also brings the user's
// theme, and signing out takes what the toasts said of their work.
watch(
  () => auth.isAuthenticated,
  (showing, wasShowing) => {
    if (showing) {
      attention.watch()
      void syncThemeFromAccount()
      // Opening a project is what a signed-in user does next.
      prefetchWhenIdle(ideView)
    } else if (wasShowing) {
      attention.unwatch()
      toasts.clear()
    }
  },
  { immediate: true },
)

// A navigation waiting on a view's code shows a bar along the top, from a
// moment in so that one that is quick doesn't flash it.
const PROGRESS_DELAY_MS = 150
const showProgress = ref(false)
let progressTimer: ReturnType<typeof setTimeout> | undefined
watch(viewLoading, (loading) => {
  clearTimeout(progressTimer)
  if (loading) progressTimer = setTimeout(() => (showProgress.value = true), PROGRESS_DELAY_MS)
  else showProgress.value = false
})
onUnmounted(() => clearTimeout(progressTimer))

async function handleLogout() {
  await auth.logout()
  router.push({ name: 'login' })
}
</script>

<template>
  <div v-if="showProgress" class="route-progress" role="progressbar" aria-label="Loading page">
    <span class="route-progress-bar" />
  </div>
  <header v-if="auth.isAuthenticated && !hideChrome" class="app-header">
    <div class="header-left">
      <RouterLink to="/" class="header-brand">Devpad</RouterLink>
      <nav class="header-nav">
        <RouterLink to="/docs" class="nav-link">Docs</RouterLink>
        <RouterLink to="/usage" class="nav-link">Usage</RouterLink>
        <RouterLink to="/settings" class="nav-link">Settings</RouterLink>
        <RouterLink v-if="auth.isAdmin" to="/admin" class="nav-link">Admin</RouterLink>
      </nav>
    </div>
    <div class="header-user">
      <InboxPopover>
        <template #trigger="{ open, toggle }">
          <button
            class="nav-inbox"
            :class="{ 'has-items': attention.count > 0, active: open }"
            :title="attention.count > 0 ? `Inbox: ${attention.count} waiting for you` : 'Inbox'"
            :aria-label="attention.count > 0 ? `Inbox, ${attention.count} waiting for you` : 'Inbox'"
            :aria-expanded="open"
            aria-haspopup="dialog"
            @click="toggle"
          >
            <svg width="16" height="16" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round">
              <path d="M22 12h-6l-2 3h-4l-2-3H2" />
              <path d="M5.45 5.11 2 12v6a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2v-6l-3.45-6.89A2 2 0 0 0 16.76 4H7.24a2 2 0 0 0-1.79 1.11z" />
            </svg>
            <span v-if="attention.count > 0" class="nav-inbox-badge">{{ attention.count }}</span>
          </button>
        </template>
      </InboxPopover>
      <span class="header-username">{{ auth.user?.username }}</span>
      <button class="btn-logout" @click="handleLogout">Sign out</button>
    </div>
  </header>
  <main class="app-main" :class="{ 'app-page': auth.isAuthenticated && !hideChrome }">
    <RouterView />
  </main>
  <ToastHost />
</template>

<style scoped>
.route-progress {
  position: fixed;
  top: 0;
  left: 0;
  right: 0;
  z-index: 1200;
  height: 2px;
  overflow: hidden;
  pointer-events: none;
  background: var(--accent-glow);
}

.route-progress-bar {
  position: absolute;
  inset: 0 auto 0 0;
  width: 40%;
  background: var(--accent);
  animation: route-progress 1.1s ease-in-out infinite;
}

@keyframes route-progress {
  from {
    transform: translateX(-100%);
  }
  to {
    transform: translateX(250%);
  }
}

@media (prefers-reduced-motion: reduce) {
  .route-progress-bar {
    width: 100%;
    animation: none;
  }
}

/* The header is drawn straight on the desk, and the page floats on it below
   as one panel, as the IDE's panels do under its title bar. */
.app-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  padding: var(--space-2) var(--space-4);
  flex-shrink: 0;
}

.header-left {
  display: flex;
  align-items: center;
  gap: var(--space-4);
}

.header-brand {
  font-weight: 500;
  font-size: var(--font-size-sm);
  color: var(--text-primary);
}

.header-nav {
  display: flex;
  align-items: center;
  gap: var(--space-1);
}

.nav-link {
  padding: var(--space-1) var(--space-3);
  font-size: var(--font-size-sm);
  color: var(--text-secondary);
  border: 0.5px solid transparent;
  border-radius: var(--radius-md);
  transition: all var(--transition-fast);
}

.nav-link:hover {
  color: var(--text-primary);
  background: var(--bg-hover);
}

/* Opens the inbox, with how many agents are waiting for the user. */
.nav-inbox {
  position: relative;
  display: flex;
  align-items: center;
  justify-content: center;
  width: 30px;
  height: 30px;
  border-radius: var(--radius-md);
  color: var(--text-secondary);
  transition: all var(--transition-fast);
}

.nav-inbox:hover,
.nav-inbox.active {
  color: var(--text-primary);
  background: var(--bg-hover);
}

.nav-inbox.has-items {
  color: var(--attention);
}

.nav-inbox-badge {
  position: absolute;
  top: 1px;
  right: 0;
  min-width: 16px;
  height: 16px;
  padding: 0 4px;
  border-radius: 999px;
  background: var(--attention);
  color: var(--text-on-accent);
  font-size: var(--font-size-2xs);
  font-weight: 700;
  line-height: 16px;
  text-align: center;
}

/* The open section is a tab of the page's own surface. */
.nav-link.router-link-active {
  color: var(--accent);
  background: var(--bg-base);
  border-color: var(--border-subtle);
}

.header-user {
  display: flex;
  align-items: center;
  gap: var(--space-3);
}

.header-username {
  color: var(--text-secondary);
  font-size: var(--font-size-sm);
}

.btn-logout {
  padding: var(--space-1) var(--space-3);
  white-space: nowrap;
  font-size: var(--font-size-sm);
  color: var(--text-secondary);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--radius-md);
  transition: all var(--transition-fast);
}

.btn-logout:hover {
  color: var(--text-primary);
  border-color: var(--border-strong);
  background: var(--bg-hover);
}

.app-main {
  flex: 1;
  overflow: auto;
}

/* The IDE, and the pages shown before signing in, lay out the desk themselves. */
.app-page {
  margin: 0 var(--panel-gap) var(--panel-gap);
  background: var(--bg-base);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--panel-radius);
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts. A phone has no room for
   the desk: the header is a bar and the page runs edge to edge. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .app-header {
    background: var(--bg-elevated);
    border-bottom: 0.5px solid var(--border-subtle);
  }

  .app-page {
    margin: 0;
    border: none;
    border-radius: 0;
  }
}

@media (max-width: 768px) {
  .app-header {
    gap: var(--space-2);
    padding: var(--space-2) var(--space-3);
  }

  .header-left {
    gap: var(--space-2);
    min-width: 0;
  }

  /* Links a narrow screen has no room for scroll: none is drawn under the inbox. */
  .header-nav {
    min-width: 0;
    overflow-x: auto;
    scrollbar-width: none;
  }

  .header-brand,
  .nav-link {
    flex-shrink: 0;
  }

  .nav-link,
  .btn-logout {
    padding: var(--space-2) var(--space-3);
  }
}

/* An admin's header (the brand, four links, the inbox and Sign out) fits a
   375px screen at these gaps. */
@media (max-width: 480px) {
  .app-header {
    padding: var(--space-2);
  }

  .header-username {
    display: none;
  }

  .header-left,
  .header-user {
    gap: var(--space-1);
  }

  .header-nav {
    gap: 0;
  }

  .nav-link {
    padding: var(--space-2) var(--space-1);
  }

  .btn-logout {
    padding: var(--space-2);
  }
}
</style>
