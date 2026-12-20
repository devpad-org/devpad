<script setup lang="ts">
import { computed } from 'vue'
import { useGitJobClock } from '@/composables/useGitJobClock'
import { useWorkspaceGitStore } from '@/stores/workspaceGit'
import { actionDoingText, elapsedText } from '@/utils/gitCopy'

// The git actions taking their time in the workspace, each with how long it
// has run and a button to stop it. Devpad stops none itself: a pull over a
// slow connection or a checkout with Git LFS is left to finish, and one that
// hangs is the user's to stop. An action that ends in moments never shows.
const git = useWorkspaceGitStore()
const { now, slow } = useGitJobClock()

const rows = computed(() =>
  slow.value.map((job) => ({
    ...job,
    doing: actionDoingText(job.action),
    elapsed: elapsedText(now.value - job.startedAt),
  }))
)
</script>

<template>
  <section v-if="rows.length > 0" class="jobs-card" aria-label="Git actions running">
    <div v-for="job in rows" :key="job.id" class="job-row">
      <span class="spinner" aria-hidden="true" />
      <span class="job-text" role="status">
        <span class="job-doing">{{ job.stopping ? `Stopping: ${job.doing.toLowerCase()}` : job.doing }}</span>
        <span class="job-elapsed">{{ job.elapsed }}</span>
      </span>
      <button
        type="button"
        class="job-stop"
        :disabled="job.stopping"
        :title="job.stopping ? 'Waiting for git to stop' : 'Stop git where it is, as ctrl-C would in a terminal'"
        @click="git.stopJob(job.id)"
      >
        {{ job.stopping ? 'Stopping…' : 'Stop' }}
      </button>
    </div>
  </section>
</template>

<style scoped>
.jobs-card {
  border: 0.5px solid var(--border-hairline);
  border-radius: var(--radius-md);
  background: var(--bg-elevated);
  overflow: hidden;
}

.job-row {
  display: flex;
  align-items: center;
  gap: 10px;
  padding: 6px var(--space-2) 6px 12px;
}

.job-row + .job-row {
  border-top: 0.5px solid var(--border-hairline);
}

.job-text {
  display: flex;
  flex: 1;
  align-items: baseline;
  gap: var(--space-2);
  min-width: 0;
}

.job-doing {
  font-size: var(--font-size-xs);
  font-weight: 500;
  color: var(--text-primary);
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.job-elapsed {
  flex-shrink: 0;
  font-size: var(--font-size-2xs);
  font-variant-numeric: tabular-nums;
  color: var(--text-tertiary);
}

.job-stop {
  display: inline-flex;
  align-items: center;
  flex-shrink: 0;
  height: 24px;
  padding: 0 10px;
  border-radius: var(--radius-md);
  color: var(--text-secondary);
  font-size: var(--font-size-xs);
  white-space: nowrap;
  transition: color var(--transition-fast), background var(--transition-fast);
}

.job-stop:hover:not(:disabled) {
  background: var(--bg-hover);
  color: var(--text-primary);
}

.job-stop:disabled {
  opacity: 0.5;
  cursor: default;
}

.spinner {
  width: 10px;
  height: 10px;
  flex-shrink: 0;
  border: 1.5px solid var(--spinner-track);
  border-top-color: var(--text-secondary);
  border-radius: 50%;
  animation: spin 0.6s linear infinite;
}

/* Matches MOBILE_MEDIA_QUERY in useMediaQuery.ts: touch-sized controls. */
@media (max-width: 768px), (pointer: coarse) and (max-height: 500px) {
  .job-doing {
    font-size: var(--font-size-sm);
  }

  .job-elapsed {
    font-size: var(--font-size-xs);
  }

  .job-stop {
    height: 40px;
  }
}
</style>
