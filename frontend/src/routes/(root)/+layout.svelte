<script lang="ts">
  import '../../app.css';
  import '../../artlist.css';
  import '../../admission.css';
  import { theme } from '#lib/stores.ts';
  import { browser } from '$app/env';
  import SiteHeader from '#lib/components/SiteHeader.svelte';
  import AutoRefresh from '#lib/components/AutoRefresh.svelte';
  import { onMount } from 'svelte';
  import { loadMe } from '#lib/account.ts';
  onMount(() => { void loadMe(); });
  $: if (browser) document.documentElement.classList.toggle('dark',$theme === 'dark');
</script>
<svelte:head><title>UAMonitor — сервери Minecraft</title><meta name="description" content="Українські Minecraft-сервери: знайдіть спільноту, перевірте онлайн та історію гравців." /></svelte:head>
<a class="skip-link" href="#main">До вмісту</a>
<SiteHeader />
<main id="main" class="site-container page-content"><AutoRefresh /><slot /></main>
<footer class="site-footer"><div class="site-container footer-content">
  <div><a class="brand footer-brand" href="/"><img src="/logo.webp" width="32" height="32" alt="" style="border-radius:8px" />UAMonitor</a><p>Знайдіть свою спільноту.<br />Грайте на українських серверах Minecraft.</p></div>
  <nav aria-label="Посилання у підвалі"><strong>Проєкт</strong><a href="/">Список серверів</a><a href="/requirements">Вимоги до серверів</a><a href="/add-server">Подати заявку</a><a href="/account">Мої сервери</a><a href="/about">Про моніторинг</a></nav>
  <div class="footer-credit"><strong>Відкритий код</strong><a href="https://github.com/Andrmist/uamonitor" target="_blank" rel="noopener noreferrer">Оригінальний UAMonitor ↗</a><a href="https://github.com/Wojtazzzz/ArtList.dev" target="_blank" rel="noopener noreferrer">Дизайн на основі ArtList.dev ↗</a><a href="/licenses/artlist-MIT.txt">Ліцензія MIT</a></div>
</div><div class="site-container footer-bottom">UAMonitor · Minecraft Java Edition<span>Історія онлайн за останні 24 години</span></div></footer>
