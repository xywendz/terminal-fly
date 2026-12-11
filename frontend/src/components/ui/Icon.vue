<script setup lang="ts">
// 轻量图标集：24×24 线性图标，用 stroke 绘制，跟随 currentColor。
const props = withDefaults(
  defineProps<{ name: string; size?: number; stroke?: number }>(),
  { size: 16, stroke: 1.8 },
);

const paths: Record<string, string[]> = {
  plus: ["M12 5v14", "M5 12h14"],
  x: ["M6 6l12 12", "M18 6L6 18"],
  check: ["M5 12.5l4.5 4.5L19 6.5"],
  trash: ["M4 7h16", "M9.5 7V4.5h5V7", "M6.5 7l1 13h9l1-13"],
  edit: ["M12 20h9", "M16.5 3.5a2.1 2.1 0 013 3L7.5 18.5 3 20l1.5-4.5z"],
  key: ["M14.5 8.5a3.5 3.5 0 11-5 5l-6 6H1.5v-2l1-1v-2h2v-2h2l1.5-1.5", "M16 6h.01"],
  server: [
    "M3.5 4.5h17v6h-17z",
    "M3.5 13.5h17v6h-17z",
    "M6.5 7.5h.01",
    "M6.5 16.5h.01",
  ],
  folder: ["M3 7.5A1.5 1.5 0 014.5 6h4l2 2h9A1.5 1.5 0 0121 9.5v8A1.5 1.5 0 0119.5 19h-15A1.5 1.5 0 013 17.5z"],
  "folder-plus": ["M3 7.5A1.5 1.5 0 014.5 6h4l2 2h9A1.5 1.5 0 0121 9.5v8A1.5 1.5 0 0119.5 19h-15A1.5 1.5 0 013 17.5z", "M12 11v5", "M9.5 13.5h5"],
  terminal: ["M3.5 4.5h17v15h-17z", "M7.5 9.5l3 2.5-3 2.5", "M12.5 15h4"],
  history: ["M3.5 12a8.5 8.5 0 108.5-8.5", "M3.5 4v4h4", "M12 7.5V12l3 2"],
  star: ["M12 3.5l2.7 5.4 6 .9-4.35 4.2 1.03 5.9L12 17l-5.38 2.9 1.03-5.9L3.3 9.8l6-.9z"],
  upload: ["M12 16.5V4.5", "M7.5 9L12 4.5 16.5 9", "M4 16v3a1.5 1.5 0 001.5 1.5h13A1.5 1.5 0 0020 19v-3"],
  download: ["M12 4.5v12", "M7.5 12l4.5 4.5L16.5 12", "M4 16v3a1.5 1.5 0 001.5 1.5h13A1.5 1.5 0 0020 19v-3"],
  settings: ["M4 6.5h16", "M4 12h16", "M4 17.5h16", "M9 4.5v4", "M15 10v4", "M8 16v3"],
  search: ["M11 4.5a6.5 6.5 0 100 13 6.5 6.5 0 000-13z", "M20 20l-4-4"],
  refresh: ["M20 12a8 8 0 10-2.6 5.9", "M20.5 5.5V11h-5.5"],
  "chevron-right": ["M9.5 6l6 6-6 6"],
  "chevron-down": ["M6 9.5l6 6 6-6"],
  "chevron-left": ["M14.5 6l-6 6 6 6"],
  /* 三个点用极短线绘制，靠 stroke-linecap: round 变成圆点。 */
  more: ["M5.5 12h.01", "M12 12h.01", "M18.5 12h.01"],
  "panel-left": ["M3.5 5.5h17v13h-17z", "M9 5.5v13"],
  play: ["M7.5 5l11 7-11 7z"],
  copy: ["M9 9h10.5v10.5H9z", "M5 15V4.5h10.5"],
  shield: ["M12 3l7.5 3v6c0 4.2-3.1 7.4-7.5 9-4.4-1.6-7.5-4.8-7.5-9V6z"],
  file: ["M6 3.5h7l5 5v12H6z", "M13 3.5v5h5"],
  "arrow-left": ["M19 12H5.5", "M11 6l-6 6 6 6"],
  link: ["M10 13.5a4 4 0 005.7 0l2.8-2.8a4 4 0 00-5.7-5.7L11.5 6.3", "M14 10.5a4 4 0 00-5.7 0L5.5 13.3a4 4 0 005.7 5.7l1.3-1.3"],
  power: ["M12 4v8", "M7.5 6.5a7 7 0 109 0"],
  clock: ["M12 4a8 8 0 100 16 8 8 0 000-16z", "M12 8v4.5l3 1.8"],
  info: ["M12 4a8 8 0 100 16 8 8 0 000-16z", "M12 11v5", "M12 7.8h.01"],
  alert: ["M12 4l8.5 15H3.5z", "M12 9.5v4", "M12 16.5h.01"],
  "split-right": ["M3.5 5.5h17v13h-17z", "M12 5.5v13"],
  "split-down": ["M3.5 5.5h17v13h-17z", "M3.5 12h17"],
  palette: [
    "M12 3.5a8.5 8.5 0 100 17c1.3 0 2-.8 2-1.9 0-1.5-1.3-1.7-1.3-2.9 0-1 .8-1.7 1.9-1.7h1.2a4.7 4.7 0 004.7-4.7c0-3.3-3.8-5.8-8.5-5.8z",
    "M7.6 10.6h.01",
    "M10.2 7.4h.01",
    "M14.2 7.4h.01",
  ],
};
</script>

<template>
  <svg
    :width="props.size"
    :height="props.size"
    viewBox="0 0 24 24"
    fill="none"
    :stroke-width="props.stroke"
    stroke="currentColor"
    stroke-linecap="round"
    stroke-linejoin="round"
    aria-hidden="true"
  >
    <path v-for="(d, i) in paths[props.name] ?? []" :key="i" :d="d" />
  </svg>
</template>
