<script lang="ts">
  import type { IconComponentProps } from "phosphor-svelte";
  import DownloadSimpleIcon from "phosphor-svelte/lib/DownloadSimpleIcon";

  let props: IconComponentProps = $props();
</script>

<DownloadSimpleIcon {...props}>
  <rect x="16" y="116" width="224" height="24" transform="rotate(45 128 128)" />
</DownloadSimpleIcon>
