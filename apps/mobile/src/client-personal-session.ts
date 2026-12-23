/** The existing signed client HTTP session, fenced to the current native
 * management view. No account IDs, codes or personal records are persisted. */
export type PersonalSession = {baseURL:string;sessionCookie?:string};
export type PersonalSessionResponse = {status:number;ok:boolean;value:unknown};
export async function readPersonalSessionJSON(
  session:PersonalSession,path:string,init:RequestInit,current:()=>boolean,send:typeof fetch=fetch,
):Promise<PersonalSessionResponse>{
  if(!current())throw new Error("PERSONAL_SESSION_CHANGED");
  if(!path.startsWith("/v1/client/")||path.startsWith("//"))throw new Error("PERSONAL_REQUEST_INVALID");
  const url=new URL(path,session.baseURL);
  if(url.origin!==new URL(session.baseURL).origin||!url.pathname.startsWith("/v1/client/"))
    throw new Error("PERSONAL_REQUEST_INVALID");
  const headers=new Headers(init.headers);
  headers.set("Accept","application/json");
  if(session.sessionCookie)headers.set("Cookie",session.sessionCookie);
  const response=await send(url.toString(),{...init,headers,credentials:"include",cache:"no-store"});
  if(!current())throw new Error("PERSONAL_SESSION_CHANGED");
  const value=response.ok&&response.status!==204?await response.json():null;
  if(!current())throw new Error("PERSONAL_SESSION_CHANGED");
  return {status:response.status,ok:response.ok,value};
}
