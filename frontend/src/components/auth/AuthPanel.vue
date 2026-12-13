<script setup lang="ts">
// The panel the pages shown before signing in (sign in, first-run setup and
// invites) float on the desk: devpad's mark over the page's heading and
// content, and under it, drawn straight on the desk as the IDE's status bar
// is, the server they belong to. The views style what they put in it with
// auth.css.

defineProps<{ heading?: string }>()

const host = window.location.host
</script>

<template>
  <div class="auth-page">
    <section class="auth-panel">
      <header class="auth-header">
        <!-- The tab icon (applyDocumentChrome in theme/index.ts), drawn from
             the same tokens so the page and its tab match in every theme. -->
        <svg class="auth-mark" viewBox="0 0 32 32" width="40" height="40" aria-hidden="true" focusable="false">
          <rect width="32" height="32" rx="7" fill="var(--bg-elevated)" />
          <rect
            x=".75"
            y=".75"
            width="30.5"
            height="30.5"
            rx="6.25"
            fill="none"
            stroke="var(--accent)"
            stroke-opacity=".45"
            stroke-width="1.5"
          />
          <text
            x="16"
            y="17.5"
            dominant-baseline="middle"
            text-anchor="middle"
            font-family="ui-monospace,Menlo,Consolas,monospace"
            font-size="19"
            font-weight="700"
            fill="var(--accent)"
          >D</text>
        </svg>
        <h1 class="auth-wordmark">Devpad</h1>
        <p v-if="heading" class="auth-heading">{{ heading }}</p>
      </header>
      <slot />
    </section>
    <p class="auth-host">{{ host }}</p>
  </div>
</template>

<style scoped>
.auth-page {
  display: flex;
  flex-direction: column;
  align-items: center;
  min-height: 100%;
  padding: var(--space-4);
}

/* A panel on the desk, like a page or an IDE panel. The auto margins above
   it and below the host centre the two together. */
.auth-panel {
  width: 100%;
  max-width: 400px;
  margin-top: auto;
  padding: var(--space-8);
  background: var(--bg-base);
  border: 0.5px solid var(--border-subtle);
  border-radius: var(--panel-radius);
}

.auth-header {
  display: flex;
  flex-direction: column;
  align-items: center;
  margin-bottom: var(--space-6);
  text-align: center;
}

/* A page with only a heading, such as an invite being checked. */
.auth-header:last-child {
  margin-bottom: 0;
}

.auth-mark {
  display: block;
  margin-bottom: var(--space-3);
}

.auth-wordmark {
  font-size: var(--font-size-xl);
  font-weight: 600;
  line-height: 1.2;
  letter-spacing: var(--tracking-xl);
  color: var(--text-primary);
}

.auth-heading {
  margin-top: var(--space-1);
  font-size: var(--font-size-sm);
  color: var(--text-secondary);
}

.auth-host {
  margin-top: var(--space-3);
  margin-bottom: auto;
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
  font-family: var(--font-mono);
  font-size: var(--font-size-xs);
  color: var(--text-tertiary);
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts. A phone has no desk: the
   panel's surface fills the screen. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .auth-page {
    background: var(--bg-base);
  }

  .auth-panel {
    padding: var(--space-6) var(--space-2);
    border: none;
    border-radius: 0;
  }
}
</style>
