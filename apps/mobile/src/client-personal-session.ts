import {bankUUID} from "../../../packages/contracts/src/academy-bank-purchase.ts";
import {parseClientPersonalView,upcomingPagePath,upcomingBookingPath,requireUpcomingPage,requireUpcomingBooking,requestPagePath,requireRequestPage,mergeUpcomingExact,type ClientPersonalView,type ClientUpcomingPage} from "../../../packages/contracts/src/client-personal.ts";
/** The existing signed client HTTP session, fenced to the current native
 * management view. No account IDs, codes or personal records are persisted. */
export type PersonalSession = {baseURL:string;sessionCookie?:string};
export type PersonalSessionResponse = {status:number;ok:boolean;value:unknown};
export async function readPersonalSessionJSON(
  session:PersonalSession,path:string,init:RequestInit,current:()=>boolean,send:typeof fetch=fetch,
):Promise<PersonalSessionResponse>{
  if(!current())throw new Error("PERSONAL_SESSION_CHANGED");
  const entitlementRead=["/v1/finance/subscriptions?","/v1/finance/ai-packages?","/v1/finance/specialist/orders?","/v1/finance/specialist/report?","/v1/live-events/me/purchases?","/v1/live-events/me/registrations?","/v1/specialist/offers/readiness?"].some(prefix=>path.startsWith(prefix))&&(!init.method||init.method==="GET")&&init.body==null;
  const subscriptionObservationRead=/^\/v1\/finance\/subscriptions\/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\/observations\?limit=10(?:&after=[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})?$/i.test(path)&&(!init.method||init.method==="GET")&&init.body==null;
  const livePurchaseDetailRead=/^\/v1\/live-events\/me\/purchases\/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i.test(path)&&(!init.method||init.method==="GET")&&init.body==null;
  const academyOrderBase="/v1/academy/bank/orders";
  const academyDetail=path.startsWith(academyOrderBase+"/")&&bankUUID.test(path.slice(academyOrderBase.length+1));
  const academyPage=path.startsWith(academyOrderBase+"?cursor=")&&bankUUID.test(path.slice(academyOrderBase.length+8));
  const academyPurchaseRead=(path===academyOrderBase||academyDetail||academyPage)&&
    (!init.method||init.method==="GET")&&init.body==null;
  const specialistReportRead=/^\/v1\/specialist\/bookings\/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\/technical-reports$/i.test(path)&&(!init.method||init.method==="GET")&&init.body==null;
  const reportWrite=(path==="/v1/booking-service-reports"||path==="/v1/specialist/booking-technical-reports")&&init.method==="POST"&&typeof init.body==="string";
  const feedbackWrite=path==="/v1/specialist-feedback"&&init.method==="POST"&&typeof init.body==="string";
  if((!path.startsWith("/v1/client/")&&!entitlementRead&&!subscriptionObservationRead&&!livePurchaseDetailRead&&!academyPurchaseRead&&!reportWrite&&!specialistReportRead&&!feedbackWrite)||path.startsWith("//"))throw new Error("PERSONAL_REQUEST_INVALID");
  const url=new URL(path,session.baseURL);
  if(url.origin!==new URL(session.baseURL).origin||(!url.pathname.startsWith("/v1/client/")&&!(subscriptionObservationRead&&url.pathname+url.search===path)&&!(livePurchaseDetailRead&&url.pathname===path)&&!(academyPurchaseRead&&(url.pathname===academyOrderBase||(academyDetail&&url.pathname===path)))&&!(reportWrite&&url.pathname===path)&&!(specialistReportRead&&url.pathname===path)&&!(feedbackWrite&&url.pathname==="/v1/specialist-feedback")&&!(entitlementRead&&["/v1/finance/subscriptions","/v1/finance/ai-packages","/v1/finance/specialist/orders","/v1/finance/specialist/report","/v1/live-events/me/purchases","/v1/live-events/me/registrations","/v1/specialist/offers/readiness"].includes(url.pathname))))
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

// Bounded, signed and context-fenced owner revalidation after a scoped 404.
// Native fetch even if slow/abort-insensitive cannot keep an unknown scope
// visible forever; the timer rejects and aborts the old transport.
export async function readPersonalBookingScope(session:PersonalSession,current:()=>boolean,send:typeof fetch=fetch,timeoutMS=5000,expectedIdentity?:string):Promise<ClientPersonalView>{
 if(expectedIdentity!==undefined&&!bankUUID.test(expectedIdentity))throw new Error("PERSONAL_SCOPE_SESSION_LOST");
 const controller=new AbortController();
 let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  const response=await Promise.race([
   readPersonalSessionJSON(session,"/v1/client/personal",{signal:controller.signal,...(expectedIdentity?{redirect:"error",headers:{"X-Client-Personal-Identity":expectedIdentity}}:{})},current,send),
   new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("PERSONAL_SCOPE_UNAVAILABLE"));},timeoutMS);}),
  ]);
  if(!current())throw new Error("PERSONAL_SESSION_CHANGED");
  if(response.status===401||response.status===403)throw new Error("PERSONAL_SCOPE_SESSION_LOST");
  if(!response.ok)throw new Error("PERSONAL_SCOPE_UNAVAILABLE");
  const view=parseClientPersonalView(response.value);
  if(expectedIdentity!==undefined&&view.identity_id!==expectedIdentity)throw new Error("PERSONAL_SCOPE_SESSION_LOST");
  return view;
 }finally{if(timer!==undefined)clearTimeout(timer);}
}

async function upcomingRead(session:PersonalSession,path:string,identity:string,current:()=>boolean,send:typeof fetch=fetch){
 const c=new AbortController();
 let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  const result=await Promise.race([
   readPersonalSessionJSON(session,path,{signal:c.signal,headers:{"X-Client-Personal-Identity":identity},redirect:"error"},current,send),
   new Promise<never>((_,reject)=>{timer=setTimeout(()=>{c.abort();reject(Error("PERSONAL_UPCOMING_TIMEOUT"));},8000);}),
  ]);
  if(!current())throw Error("PERSONAL_SESSION_CHANGED");
  if(result.status===401||result.status===403)throw Object.assign(Error("PERSONAL_UPCOMING_SESSION_CHANGED"),{status:403});
  if(result.status===409)throw Object.assign(Error("PERSONAL_UPCOMING_CHANGED"),{status:409});
  if(!result.ok)throw Error("PERSONAL_UPCOMING_UNAVAILABLE");
  return result.value;
 }finally{if(timer!==undefined)clearTimeout(timer);}
}
export async function readPersonalHistoryPage(session:PersonalSession,identity:string,after:string,current:()=>boolean,send:typeof fetch=fetch){
 const path="/v1/client/personal"+(after?"?history_cursor="+encodeURIComponent(after):"");
 const view=parseClientPersonalView(await upcomingRead(session,path,identity,current,send));
 if(view.identity_id!==identity)throw Object.assign(Error("PERSONAL_HISTORY_SESSION_CHANGED"),{status:403});
 return view;
}
export async function readPersonalUpcomingPage(session:PersonalSession,identity:string,after:string,current:()=>boolean,send:typeof fetch=fetch){
 return requireUpcomingPage(await upcomingRead(session,upcomingPagePath(after),identity,current,send),identity,after);
}
export async function readPersonalUpcomingBooking(session:PersonalSession,identity:string,id:string,current:()=>boolean,send:typeof fetch=fetch){
 return requireUpcomingBooking(await upcomingRead(session,upcomingBookingPath(id),identity,current,send),identity,id);
}

// Only an upcoming selection may be outside a refreshed upcoming page.
 // Historical review selections belong to a different stream.
export async function readPersonalUpcomingFirstPageSelection(session:PersonalSession,view:ClientPersonalView,page:ClientUpcomingPage,selected:string|null,current:()=>boolean,send:typeof fetch=fetch){
 if(!current())throw Error("PERSONAL_SESSION_CHANGED");
 if(!selected||!view.upcoming.some(x=>x.booking_id===selected)||page.items.some(x=>x.booking_id===selected))return null;
 const item=await readPersonalUpcomingBooking(session,view.identity_id,selected,current,send);
 return {bookingID:selected,item};
}

export async function resolvePersonalUpcomingFocus(session:PersonalSession,view:ClientPersonalView,id:string,current:()=>boolean,send:typeof fetch=fetch){
 if(!current())throw Error("PERSONAL_SESSION_CHANGED");
 const present=view.upcoming.find(x=>x.booking_id===id);
 if(present)return {view,item:present};
 const exact=await readPersonalUpcomingBooking(session,view.identity_id,id,current,send);
 return {view:exact?mergeUpcomingExact(view,exact):view,item:exact};
}

export async function readPersonalRequestPage(session:PersonalSession,identity:string,after:string,current:()=>boolean,send:typeof fetch=fetch){
 return requireRequestPage(await upcomingRead(session,requestPagePath(after),identity,current,send),identity,after);
}
