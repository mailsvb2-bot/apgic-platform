import {bookingCalendarPagePath} from "../../../packages/contracts/src/booking-calendar-export.ts";
import {rescheduleAnchorMatches,type RescheduleAppointment} from "../../../packages/contracts/src/booking-reschedule-request.ts";
import {readPersonalBookingScope,type PersonalSession} from "./client-personal-session.ts";
import {readReschedules} from "./booking-reschedule-client.ts";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {readNativePrivateCalendarSnapshot} from "./native-calendar-snapshot.ts";

// The existing participant booking owner and same signed account must
// corroborate the exact calendar snapshot before the browser handoff.
export async function openNativeBookingCalendar(session:PersonalSession,booking:RescheduleAppointment,identity:string,current:()=>boolean,open:(url:string)=>Promise<unknown>,send:typeof fetch=fetch,timeoutMS=8000):Promise<boolean>{
 const path=bookingCalendarPagePath(booking.booking_id);
 const valid=(value:RescheduleAppointment)=>rescheduleAnchorMatches(booking,value)&&Date.parse(value.ends_at)>Date.now();
 if(!current()||!valid(booking))throw Error("CALENDAR_UNAVAILABLE");
 await readPersonalBookingScope(session,current,send,timeoutMS,identity);
 const content=await readNativePrivateCalendarSnapshot(session,booking.booking_id,identity,"booking",current,send,timeoutMS);
 // The server renders calendar times at UTC second precision; require the
 // exact selected confirmed appointment, not just a well-formed file.
 const utc=(value:string)=>new Date(value).toISOString().replace(/[-:]/g,"").replace(/\.\d{3}Z$/,"Z");
 const lines=content.split("\r\n");
 if(lines[9]!=="DTSTART:"+utc(booking.starts_at)||lines[10]!=="DTEND:"+utc(booking.ends_at))throw Error("CALENDAR_BOOKING_CHANGED");
 if(!current())throw Error("CALENDAR_SESSION_CHANGED");
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 let fresh;
 try{
  fresh=await Promise.race([
   readReschedules(session,booking.booking_id,()=>current()&&!controller.signal.aborted,send,undefined,controller.signal),
   new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(Error("CALENDAR_TIMEOUT"));},timeoutMS)})
  ]);
 }finally{if(timer!==undefined)clearTimeout(timer);controller.abort();}
 if(!valid(fresh.booking))throw Error("CALENDAR_BOOKING_CHANGED");
 await readPersonalBookingScope(session,current,send,timeoutMS,identity);
 if(!current())return false;
 await open(canonicalAPGICOrigin+path);return true;
}
