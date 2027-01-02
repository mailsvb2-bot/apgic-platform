import {liveCalendarAvailable,liveEventCalendarPagePath} from "../../../packages/contracts/src/booking-calendar-export.ts";
import {readNativeLiveRegistration} from "./native-live-registration-client.ts";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {readNativePrivateCalendarSnapshot} from "./native-calendar-snapshot.ts";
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
 const id=await verify(registrationID);
 await readNativePrivateCalendarSnapshot(session,eventID,identity,"live-event",current,send,timeoutMS);
 await verify(id);if(!current())return false;
 await open(canonicalAPGICOrigin+liveEventCalendarPagePath(eventID));return true;
}
