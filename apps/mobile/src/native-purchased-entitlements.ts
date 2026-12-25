import {readPersonalBookingScope,type PersonalSession} from "./client-personal-session.ts";
import {requireStoreSubscriptionHistory} from "../../../packages/contracts/src/store-subscription-history.ts";
import {requireAIPackageHistory} from "../../../packages/contracts/src/ai-package-history.ts";
import type {StoreSubscriptionHistory,AIPackageHistory} from "../../../packages/contracts/src/generated/apgic-v1";
export type NativeEntitlementKind="subscriptions"|"ai-packages";
export type NativeEntitlementHistory={kind:"subscriptions";page:StoreSubscriptionHistory}|{kind:"ai-packages";page:AIPackageHistory};
export const nativeEntitlementPageLimit=20;
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
// Use the current signed account, not local storage or a caller-supplied
// account in the request. Revalidate exact owner on both sides of the read.
export async function readNativeEntitlementHistory(session:PersonalSession,identity:string,kind:NativeEntitlementKind,after:string,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000):Promise<NativeEntitlementHistory>{
 if(!uuid.test(identity)||!["subscriptions","ai-packages"].includes(kind)||(after&&!uuid.test(after))||!current())throw new Error("ENTITLEMENT_SCOPE_INVALID");
 const owner=async()=>{
  const scope=await readPersonalBookingScope(session,current,send,timeoutMS);
  if(scope.identity_id!==identity||!current())throw new Error("ENTITLEMENT_SESSION_CHANGED");
 };
 await owner();
 const controller=new AbortController();
 let timer:ReturnType<typeof setTimeout>|undefined;
 const read=async()=>{
  if(!current())throw new Error("ENTITLEMENT_SESSION_CHANGED");
  const url=new URL("/v1/finance/"+kind,session.baseURL);
  url.searchParams.set("limit",String(nativeEntitlementPageLimit));if(after)url.searchParams.set("after",after);
  const headers=new Headers({Accept:"application/json"});if(session.sessionCookie)headers.set("Cookie",session.sessionCookie);
  const response=await send(url.href,{method:"GET",credentials:"include",cache:"no-store",headers,signal:controller.signal});
  if(!current())throw new Error("ENTITLEMENT_SESSION_CHANGED");
  if(response.status===401||response.status===403)throw new Error("PERSONAL_SCOPE_SESSION_LOST");
  if(!response.ok)throw new Error("ENTITLEMENT_HISTORY_UNAVAILABLE");
  const payload=await response.json();
  if(!current())throw new Error("ENTITLEMENT_SESSION_CHANGED");
  if(kind==="subscriptions")return {kind,page:requireStoreSubscriptionHistory(payload,nativeEntitlementPageLimit)} as const;
  const page=requireAIPackageHistory(payload,nativeEntitlementPageLimit);
  if(page.identity_id!==identity)throw new Error("ENTITLEMENT_SESSION_CHANGED");
  return {kind,page} as const;
 };
 try{
  const verified=await Promise.race([read(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("ENTITLEMENT_HISTORY_TIMEOUT"));},timeoutMS);})]);
  await owner();
  return verified;
 }finally{if(timer!==undefined)clearTimeout(timer);}
}
export function nativeEntitlementFreshMS(value:NativeEntitlementHistory):number{
 if(value.kind==="subscriptions")return 60_000;
 const page=value.page;
 return Math.min(60_000,...page.items.filter(item=>item.state==="ACTIVE").map(item=>Math.max(0,Date.parse(item.valid_until)-Date.parse(page.observed_at))));
}
