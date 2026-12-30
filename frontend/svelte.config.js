import { vitePreprocess } from '@sveltejs/vite-plugin-svelte'

const IGNORED_DEPRECATIONS = new Set([
  'const_tag_deprecated',
  'class_directive_deprecated',
  'action_deprecated',
])

export default {
  // Consult https://svelte.dev/docs#compile-time-svelte-preprocess
  // for more information about preprocessors
  preprocess: vitePreprocess(),
  onwarn(warning, handler) {
    if (IGNORED_DEPRECATIONS.has(warning.code)) return
    handler(warning)
  },
}
