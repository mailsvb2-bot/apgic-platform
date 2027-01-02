import {readPersonalBookingScope,readPersonalSessionJSON,type PersonalSession} from "./client-personal-session.ts";
import {readNativeSubscriptionObservationPage} from "./native-subscription-observation-page.ts";
import {readNativeLivePurchaseDetail} from "./native-live-purchase-detail.ts";
import {requireStoreSubscriptionHistory} from "../../../packages/contracts/src/store-subscription-history.ts";
import {requireAIPackageHistory} from "../../../packages/contracts/src/ai-package-history.ts";
import {requireLiveEventPurchaseHistory,livePurchasePath,type LivePurchaseDetail} from "../../../packages/contracts/src/live-event-purchase-history.ts";
import {requireFreeLiveRegistrationHistory,freeLiveHistoryPath,freeLiveMayCancel,freeLiveMayReregister} from "../../../packages/contracts/src/free-live-registration-history.ts";
import type {StoreSubscriptionHistory,AIPackageHistory,LiveEventPurchaseHistory,FreeLiveRegistrationHistory,FreeLiveRegistrationItem,StoreSubscriptionObservationPage} from "../../../packages/contracts/src/generated/apgic-v1";
import {sameFreeRegistrationEpisode,type FreeRegistrationOperation} from "../../../packages/contracts/src/free-live-registration.ts";
import {changeNativeFreeRegistration,readNativeRegistrationScope} from "./native-live-registration-client.ts";
export type NativeEntitlementKind="subscriptions"|"ai-packages"|"live-event-purchases"|"free-live-event-registrations";
export type NativeEntitlementHistory={kind:"subscriptions";page:StoreSubscriptionHistory}|{kind:"ai-packages";page:AIPackageHistory}|{kind:"live-event-purchases";page:LiveEventPurchaseHistory}|{kind:"free-live-event-registrations";page:FreeLiveRegistrationHistory};
export type NativeEntitlementView=NativeEntitlementHistory|{kind:"subscription-observations";page:StoreSubscriptionObservationPage}|{kind:"live-event-purchase-detail";detail:LivePurchaseDetail};
export type NativeSubscriptionSelection={entitlementID:string;after:string};
export type NativeEntitlementSelection=NativeSubscriptionSelection|{purchaseHoldID:string};
export const nativeEntitlementPageLimit=20;
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
// Use the current signed account, not local storage or a caller-supplied
// account in the request. Revalidate exact owner on both sides of the read.
export async function readNativeEntitlementHistory(session:PersonalSession,identity:string,kind:NativeEntitlementKind,after:string,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000):Promise<NativeEntitlementHistory>{
 if(!uuid.test(identity)||!["subscriptions","ai-packages","live-event-purchases","free-live-event-registrations"].includes(kind)||(after&&!uuid.test(after))||!current())throw new Error("ENTITLEMENT_SCOPE_INVALID");
 const owner=async()=>{
  const scope=await readPersonalBookingScope(session,current,send,timeoutMS);
  if(scope.identity_id!==identity||!current())throw new Error("ENTITLEMENT_SESSION_CHANGED");
 };
 await owner();
 const controller=new AbortController();
 let timer:ReturnType<typeof setTimeout>|undefined;
 const read=async()=>{
  if(!current())throw new Error("ENTITLEMENT_SESSION_CHANGED");
  const query=new URLSearchParams({limit:String(nativeEntitlementPageLimit)});if(after)query.set("after",after);
  const response=await readPersonalSessionJSON(session,kind==="live-event-purchases"?livePurchasePath(after):kind==="free-live-event-registrations"?freeLiveHistoryPath(after):"/v1/finance/"+kind+"?"+query,{method:"GET",signal:controller.signal},current,send);
  if(!current())throw new Error("ENTITLEMENT_SESSION_CHANGED");
  if(response.status===401||response.status===403)throw new Error("PERSONAL_SCOPE_SESSION_LOST");
  if(!response.ok)throw new Error("ENTITLEMENT_HISTORY_UNAVAILABLE");
  const payload=response.value;
  if(kind==="subscriptions"){
   const page=requireStoreSubscriptionHistory(payload,nativeEntitlementPageLimit);
   if(page.identity_id!==identity)throw new Error("ENTITLEMENT_SESSION_CHANGED");
   return {kind,page} as const;
  }
  if(kind==="live-event-purchases") {
   const page=requireLiveEventPurchaseHistory(payload,identity,nativeEntitlementPageLimit);
   return {kind,page} as const;
  }
  if(kind==="free-live-event-registrations"){return {kind,page:requireFreeLiveRegistrationHistory(payload,identity,nativeEntitlementPageLimit)} as const;}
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
/** An opened exact record has its own signed owner endpoint. It must not
 * depend on ordinary list availability, ordering or pagination while open. */
export async function readNativeEntitlementView(session:PersonalSession,identity:string,kind:NativeEntitlementKind,after:string,selection:NativeEntitlementSelection|null,current:()=>boolean,send:typeof fetch=fetch):Promise<NativeEntitlementView>{
 if(selection){
  if("purchaseHoldID" in selection){
   if(kind!=="live-event-purchases")throw Error("ENTITLEMENT_SCOPE_INVALID");
   return {kind:"live-event-purchase-detail",detail:await readNativeLivePurchaseDetail(session,identity,selection.purchaseHoldID,current,send)};
  }
  if(kind!=="subscriptions")throw Error("ENTITLEMENT_SCOPE_INVALID");
  return {kind:"subscription-observations",page:await readNativeSubscriptionObservationPage(session,identity,selection.entitlementID,selection.after,current,send)};
 }
 return readNativeEntitlementHistory(session,identity,kind,after,current,send);
}
export function nativeEntitlementFreshMS(value:NativeEntitlementView):number{
 if(value.kind!=="ai-packages")return 5_000;
 const page=value.page;
 return Math.min(5_000,...page.items.filter(item=>item.state==="ACTIVE").map(item=>Math.max(0,Date.parse(item.valid_until)-Date.parse(page.observed_at))));
}

/** Both cancellation and re-registration bind the exact episode explicitly
 * selected in signed free-event history. The existing conditional mutation
 * owner remains authoritative, and its exact returned episode must also be
 * present in the refreshed same history page. No checkout or media handoff. */
async function changeNativeFreeRegistrationFromHistory(session:PersonalSession,identity:string,after:string,selected:FreeLiveRegistrationItem,operation:FreeRegistrationOperation,current:()=>boolean,send:typeof fetch,timeoutMS:number):Promise<Extract<NativeEntitlementHistory,{kind:"free-live-event-registrations"}>>{
 const mayChange=operation==="unregister"?freeLiveMayCancel:freeLiveMayReregister;
 if(!current()||!mayChange(selected))throw new Error("LIVE_FREE_HISTORY_CHANGED");
 const read=async()=>{
  const fresh=await readNativeEntitlementHistory(session,identity,"free-live-event-registrations",after,current,send,timeoutMS);
  if(!current()||fresh.kind!=="free-live-event-registrations")throw new Error("ENTITLEMENT_SESSION_CHANGED");
  return fresh;
 };
 const before=await read();
 const item=before.page.items.find(row=>sameFreeRegistrationEpisode(row,selected));
 if(!item||!mayChange(item))throw new Error("LIVE_FREE_HISTORY_CHANGED");
 const scope=await readNativeRegistrationScope(session,item.event_id,current,send,timeoutMS);
 if(scope.identity!==identity||!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
 if(!scope.conditional)throw new Error("LIVE_REGISTRATION_CONDITIONAL_UNAVAILABLE");
 if(!scope.registration||scope.registration.state!==(operation==="unregister"?"REGISTERED":"CANCELLED")||scope.registration.event_state!=="PUBLISHED"||!sameFreeRegistrationEpisode(scope.registration,selected)||!mayChange(item))throw new Error("LIVE_FREE_HISTORY_CHANGED");
 const result=await changeNativeFreeRegistration(session,item.event_id,scope,operation,current,send,timeoutMS);
 const confirmed=await read();
 if(!confirmed.page.items.some(row=>sameFreeRegistrationEpisode(row,result)&&row.registration_state===result.state))throw new Error("LIVE_FREE_HISTORY_UNCONFIRMED");
 return confirmed;
}
export function cancelNativeFreeRegistrationFromHistory(session:PersonalSession,identity:string,after:string,selected:FreeLiveRegistrationItem,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000){
 return changeNativeFreeRegistrationFromHistory(session,identity,after,selected,"unregister",current,send,timeoutMS);
}
export function reregisterNativeFreeRegistrationFromHistory(session:PersonalSession,identity:string,after:string,selected:FreeLiveRegistrationItem,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000){
 return changeNativeFreeRegistrationFromHistory(session,identity,after,selected,"registrations",current,send,timeoutMS);
}
