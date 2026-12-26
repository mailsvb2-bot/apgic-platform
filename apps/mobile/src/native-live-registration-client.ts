import {readPersonalBookingScope,type PersonalSession} from "./client-personal-session.ts";
import {validLiveSeatID} from "../../../packages/contracts/src/live-event-seat.ts";
import {requireLiveEventNotices} from "../../../packages/contracts/src/live-event-notices.ts";
import type {LiveRegistration} from "../../../packages/contracts/src/r9-live-events.ts";
/** Same signed registration owner as Web; never trust a public listing or a stale account. */
export async function readNativeLiveRegistration(session:PersonalSession,eventID:string,current:()=>boolean,mutation?:"registrations"|"unregister",send:typeof fetch=fetch,timeoutMS=8000):Promise<LiveRegistration|null>{
 if(!validLiveSeatID(eventID)||!current())throw new Error("LIVE_REGISTRATION_INVALID");
 const origin=new URL(session.baseURL);
 const local=origin.protocol==="http:"&&["localhost","127.0.0.1"].includes(origin.hostname);
 if((origin.protocol!=="https:"&&!local)||origin.username||origin.password||origin.search||origin.hash||origin.pathname!=="/")throw new Error("LIVE_REGISTRATION_INVALID");
 const owner=async()=>{if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");const scope=await readPersonalBookingScope(session,current,send,timeoutMS);if(!current()||!validLiveSeatID(scope.identity_id))throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");return scope.identity_id};
 const identity=await owner(),prefix="/v1/live-events/"+eventID+"/",controller=new AbortController();
 let timer:ReturnType<typeof setTimeout>|undefined;
 const request=async(path:string,method:"POST"|"GET")=>{
  if(!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  const headers=new Headers({Accept:"application/json","X-Live-Identity":identity});if(session.sessionCookie)headers.set("Cookie",session.sessionCookie);
  const response=await send(new URL(prefix+path,origin).toString(),{method,headers,cache:"no-store",credentials:"include",redirect:"error",signal:controller.signal});
  if(!current()||response.status===401||response.status===403)throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  return response;
 };
 try{return await Promise.race([(async()=>{
  if(mutation){const response=await request(mutation,"POST");if(!response.ok)throw new Error("LIVE_REGISTRATION_UNAVAILABLE");}
  const response=await request("registration","GET");
  if(response.status===404){if(await owner()!==identity||!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");return null;}
  if(!response.ok)throw new Error("LIVE_REGISTRATION_UNAVAILABLE");
  const value=await response.json() as LiveRegistration;
  if(!value||value.event_id!==eventID||value.identity_id!==identity||!validLiveSeatID(value.id)||!["REGISTERED","CANCELLED"].includes(value.state)
    ||!["PUBLISHED","LIVE","COMPLETED","CANCELLED"].includes(value.event_state??"")||!Number.isFinite(Date.parse(value.registered_at)))throw new Error("LIVE_REGISTRATION_INVALID");
  value.notices=requireLiveEventNotices(value.notices);
  if(value.notices.some(n=>(n.purpose==="LIVE_EVENT_REGISTERED"||n.purpose==="LIVE_EVENT_REMINDER")&&(value.event_state==="CANCELLED"||value.state!=="REGISTERED")))throw new Error("LIVE_REGISTRATION_INVALID");
  if(await owner()!==identity||!current())throw new Error("LIVE_REGISTRATION_SESSION_CHANGED");
  if(mutation==="registrations"&&value.state!=="REGISTERED"||mutation==="unregister"&&value.state!=="CANCELLED")throw new Error("LIVE_REGISTRATION_UNAVAILABLE");
  return value;
 })(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("LIVE_REGISTRATION_TIMEOUT"));},timeoutMS)})]);}finally{if(timer!==undefined)clearTimeout(timer);}
}
