<script lang="ts">
  import { page } from '$app/state';
  import { afterNavigate } from '$app/navigation';
  import { me, request } from '#lib/account.ts';
  import { theme } from '#lib/stores.ts';
  import Icon from './Icon.svelte';
  const links = [{ href: '/', label: 'Сервери' }, { href: '/requirements', label: 'Вимоги' }, { href: '/about', label: 'Про моніторинг' }];
  let open = $state<'' | 'menu' | 'account'>('');
  let message = $state('');
  let header: HTMLElement;
  let menuButton = $state<HTMLButtonElement>();
  let accountButton = $state<HTMLButtonElement>();
  const path = $derived(page.url.pathname);
  const user = $derived($me?.user);
  const active = (href: string) => path === href || (href === '/' && path.startsWith('/server/'));
  const themeLabel = $derived($theme === 'dark' ? 'Світла тема' : 'Темна тема');
  const toggle = (name: 'menu' | 'account') => { message = ''; open = open === name ? '' : name; };
  const switchTheme = () => theme.set($theme === 'dark' ? 'light' : 'dark');
  afterNavigate(() => { open = ''; });
  function keydown(event: KeyboardEvent) {
    if (event.key !== 'Escape' || !open) return;
    (open === 'menu' ? menuButton : accountButton)?.focus();
    open = '';
  }
  async function logout() {
    try { await request('auth/logout', 'POST'); location.assign('/'); }
    catch (error) { message = error instanceof Error ? error.message : ''; }
  }
</script>
<svelte:window onkeydown={keydown} onclick={(event) => { if (open && !event.composedPath().includes(header)) open = ''; }} />
{#snippet accountItems()}
  <a href="/account" class="menu-item" aria-current={active('/account') ? 'page' : undefined}><Icon name="server" />Мої сервери</a>
  {#if user?.admin}<a href="/admin" class="menu-item" aria-current={active('/admin') ? 'page' : undefined}><Icon name="check" />Адмінка</a>{/if}
  <button type="button" class="menu-item" onclick={logout}><Icon name="arrow" />Вийти</button>
  {#if message}<p class="menu-message" role="status">{message}</p>{/if}
{/snippet}
<header class="site-header" bind:this={header}>
  <div class="site-container nav-content">
    <a class="brand" href="/" aria-label="UAMonitor — головна"><img src="/logo.webp" width="40" height="40" alt="" style="border-radius:10px" /><span>UAMonitor</span></a>
    <nav class="nav-links" aria-label="Головна навігація">
      {#each links as link (link.href)}<a href={link.href} aria-current={active(link.href) ? 'page' : undefined}>{link.label}</a>{/each}
      <a href="/random" data-sveltekit-reload>Випадковий сервер</a>
    </nav>
    <div class="nav-actions">
      <button type="button" class="icon-button nav-wide" aria-label={themeLabel} title={themeLabel} onclick={switchTheme}><Icon name={$theme === 'dark' ? 'sun' : 'moon'} /></button>
      {#if user}
        <div class="account-menu nav-wide">
          <button type="button" class="button" bind:this={accountButton} aria-expanded={open === 'account'} aria-controls="account-menu" onclick={() => toggle('account')}><Icon name="users" size={16} /><span class="account-name">{user.name}</span><span class="menu-arrow" class:turned={open === 'account'}><Icon name="chevron" size={14} /></span></button>
          {#if open === 'account'}<div class="account-dropdown" id="account-menu">{@render accountItems()}</div>{/if}
        </div>
      {:else if $me?.enabled}<a class="button nav-wide" href="/account">Увійти</a>{/if}
      <a class="button button-primary" href="/add-server"><Icon name="plus" size={16} /><span>Додати<span class="nav-long">&nbsp;сервер</span></span></a>
      <button type="button" class="icon-button nav-burger" bind:this={menuButton} aria-label={open === 'menu' ? 'Закрити меню' : 'Відкрити меню'} aria-expanded={open === 'menu'} aria-controls="mobile-menu" onclick={() => toggle('menu')}><Icon name={open === 'menu' ? 'close' : 'menu'} size={20} /></button>
    </div>
  </div>
  {#if open === 'menu'}
    <nav class="mobile-menu" id="mobile-menu" aria-label="Меню"><div class="site-container">
      {#each links as link (link.href)}<a href={link.href} class="menu-item" aria-current={active(link.href) ? 'page' : undefined}>{link.label}</a>{/each}
      <a href="/random" class="menu-item" data-sveltekit-reload>Випадковий сервер</a>
      {#if $me?.enabled}<div class="menu-group">
        {#if user}<p class="menu-user">{user.name} <span>@{user.username}</span></p>{@render accountItems()}
        {:else}<a href="/account" class="menu-item"><Icon name="users" />Увійти через Discord</a>{/if}</div>{/if}
      <div class="menu-group"><button type="button" class="menu-item" onclick={switchTheme}><Icon name={$theme === 'dark' ? 'sun' : 'moon'} />{themeLabel}</button></div>
    </div></nav>
  {/if}
</header>
