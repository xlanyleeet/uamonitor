import adapter from '@sveltejs/adapter-node';
import { sveltekit } from '@sveltejs/kit/vite';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import { defineConfig } from 'vite';
const turnstile = 'https://challenges.cloudflare.com';
const csp = {
  mode: 'nonce',
  directives: {
    'default-src': ['self'],
    'script-src': ['self', turnstile],
    'frame-src': [turnstile],
    'style-src': ['self', 'unsafe-inline'],
    'img-src': ['self', 'data:'],
    'object-src': ['none'],
    'base-uri': ['self'],
    'form-action': ['self']
  }
};
export default defineConfig({ plugins: [sveltekit({ adapter: adapter(), preprocess: vitePreprocess(), csp })] });
