import {liveCalendarAvailable,liveEventCalendarDownloadPath,liveEventCalendarPagePath,privateCalendarSnapshotValid} from "../../../packages/contracts/src/booking-calendar-export.ts";
import {readNativeLiveRegistration} from "./native-live-registration-client.ts";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import type {PersonalSession} from "./client-personal-session.ts";

// Native has no second calendar owner or token-bearing browser link. Verify the
// actual signed snapshot and current registration, then hand off only an event
// reference to the canonical APGIC browser page (which authenticates again).
export async function openNativeLiveCalendar(session:PersonalSession,eventID:string,identity:string,paid:boolean,registrationID:string|undefined,current:()=>boolean,open:(url:string)=>Promise<unknown>,send:typeof fetch=fetch,timeoutMS=8000):Promise<boolean>{
 const verify=async(expected?:string)=>{
  const reg=await readNativeLiveRegistration(session,eventID,current,undefined,send,timeoutMS);
  if(!current()||!reg||reg.identity_id!==identity||(expected&&reg.id!==expected)||!liveCalendarAvailable(reg.event_state??"",reg.state,paid?reg.payment_verified===true:reg.payment_verified!==true))throw new Error("LIVE_EVENT_CALENDAR_UNAVAILABLE");
  return reg.id;
 };
 const id=await verify(registrationID),controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 try {
  const content=await Promise.race([(async()=>{
   if(!current())throw new Error("LIVE_EVENT_CALENDAR_SESSION_CHANGED");
   const headers=new Headers({Accept:"text/calendar","X-Live-Identity":identity});if(session.sessionCookie)headers.set("Cookie",session.sessionCookie);
   const response=await send(new URL(liveEventCalendarDownloadPath(eventID),session.baseURL),{method:"GET",headers,cache:"no-store",credentials:"include",redirect:"error",signal:controller.signal});
   if(!current()||!response.ok||!response.headers.get("content-type")?.toLowerCase().startsWith("text/calendar"))throw new Error("LIVE_EVENT_CALENDAR_UNAVAILABLE");
   return await response.text();
  })(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(new Error("LIVE_EVENT_CALENDAR_TIMEOUT"));},timeoutMS)})]);
  if(!privateCalendarSnapshotValid(content,"live-event"))throw new Error("LIVE_EVENT_CALENDAR_INVALID");
  await verify(id);if(!current())return false;
  await open(canonicalAPGICOrigin+liveEventCalendarPagePath(eventID));return true;
 }finally{if(timer!==undefined)clearTimeout(timer);controller.abort();}
}
