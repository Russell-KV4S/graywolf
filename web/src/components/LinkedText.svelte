<script>
  import { linkify } from '../lib/linkify.js';

  let { text } = $props();
</script>

<!-- Kept on one line: surrounding whitespace would show up inside messages. -->
{#each linkify(text) as part}{#if part.href}<a class="linked-text" href={part.href} target="_blank" rel="noopener noreferrer">{part.text}</a>{:else}{part.text}{/if}{/each}

<style>
  .linked-text {
    color: var(--accent);
    text-decoration: underline;
    word-break: break-all;
  }
</style>
