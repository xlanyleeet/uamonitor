import { writable } from 'svelte/store';
import { browser } from '$app/env';
let initial = 'light';
let forced = false;
if (browser) {
  try {
    const requested = new URLSearchParams(location.search).get('theme');
    forced = !!requested;
    initial = requested || localStorage.getItem('theme') || 'light';
  } catch {}
}
export const theme = writable(initial === 'dark' ? 'dark' : 'light');
// An embed's ?theme= must not overwrite the visitor's own choice.
if (browser) theme.subscribe(value => { if (forced) { forced = false; return; } try { localStorage.setItem('theme', value); } catch {} });
