import { error } from '@sveltejs/kit';
import type { PageServerLoad } from './$types';
import { api } from '#lib/server/api.ts';
import { withIconURL } from '#lib/server/compact.ts';
import type { Server, GraphServer, ServerHistory } from '#lib/types.ts';
export const load: PageServerLoad = async ({ fetch,params,getClientAddress }) => {
  if (!/^[1-9][0-9]*$/.test(params.server) || Number(params.server)>2147483647) error(400,'Некоректний ID сервера');
  const [server,graph,history] = await Promise.all([api<Server>(fetch,'servers/'+params.server,getClientAddress()),api<GraphServer>(fetch,'graph/'+params.server,getClientAddress()),
    // The profile stays useful without the long history.
    api<ServerHistory>(fetch,'history/'+params.server,getClientAddress()).catch(()=>null)]);
  return {server:{...withIconURL(server),graph},history};
};
