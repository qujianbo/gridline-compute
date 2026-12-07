<script setup lang="ts">
import { useRoute } from "vue-router";
import { defineAsyncComponent } from "vue";
import LiveLedger from "./features/resources/LiveLedger.vue";
const route = useRoute(),
  DemoShell = defineAsyncComponent(() => import("./DemoShell.vue"));
</script>
<template>
  <DemoShell v-if="route.path.startsWith('/demo')" /><LiveLedger v-else />
</template>
