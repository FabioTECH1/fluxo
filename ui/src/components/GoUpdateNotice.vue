<template>
  <section v-if="updates.failure.value" aria-label="Go toolchain maintenance" class="mx-auto w-full max-w-6xl px-6 pt-3">
    <PersistentFailureBanner title="Go toolchain change needs attention."
      :reason="updates.failure.value.error || 'Review the installed versions before trying again.'"
      :output="updates.failure.value.error" modal-title="Go toolchain details" :dismissible="false">
      <template #actions>
        <AppButton v-if="!isCurrentDestination('/runtime/go')" to="/runtime/go" variant="secondary" size="sm">Open Go</AppButton>
      </template>
    </PersistentFailureBanner>
  </section>
</template>

<script setup lang="ts">
import { onMounted, onUnmounted } from 'vue';
import { useGoCompilerNotifications } from '../composables/useGoCompilerNotifications';
import { useNotificationNavigation } from '../composables/useNotificationNavigation';
import AppButton from './AppButton.vue';
import PersistentFailureBanner from './PersistentFailureBanner.vue';
const updates = useGoCompilerNotifications();
const { isCurrentDestination } = useNotificationNavigation();
onMounted(updates.start);
onUnmounted(updates.stop);
</script>
