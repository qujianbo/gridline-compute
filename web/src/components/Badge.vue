<script setup lang="ts">
import { states, type Status } from "../api/mock";
defineProps<{ value: Status }>();
</script>
<template>
  <span class="badge" :class="'state-' + states.indexOf(value)"
    ><i />{{ value }}</span
  >
</template>
