import type { Handle } from '@sveltejs/kit/hooks';

// Only the /s/ cards are meant for other sites' iframes.
export const handle: Handle = async ({ event, resolve }) => {
  const response = await resolve(event);
  if (!event.url.pathname.startsWith('/s/')) response.headers.set('X-Frame-Options', 'DENY');
  return response;
};
