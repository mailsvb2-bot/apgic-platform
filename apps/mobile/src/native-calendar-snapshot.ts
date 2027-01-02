import {bookingCalendarDownloadPath,liveEventCalendarDownloadPath,privateCalendarSnapshotValid} from "../../../packages/contracts/src/booking-calendar-export.ts";
import type {PersonalSession} from "./client-personal-session.ts";

// Both native calendar surfaces use the same signed, bounded snapshot read.
// This does not save/export the content: the existing canonical browser
// page independently authenticates and downloads its current snapshot.
export async function readNativePrivateCalendarSnapshot(session:PersonalSession,id:string,identity:string,kind:"booking"|"live-event",current:()=>boolean,send:typeof fetch=fetch,timeoutMS=8000):Promise<string>{
 const path=kind==="booking"?bookingCalendarDownloadPath(id):liveEventCalendarDownloadPath(id);
 const origin=new URL(session.baseURL);
 const local=origin.protocol==="http:"&&["localhost","127.0.0.1"].includes(origin.hostname);
 if((origin.protocol!=="https:"&&!local)||origin.username||origin.password||origin.search||origin.hash||origin.pathname!=="/")throw Error("CALENDAR_ORIGIN_INVALID");
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>|undefined;
 try{
  return await Promise.race([(async()=>{
   if(!current())throw Error("CALENDAR_SESSION_CHANGED");
   const headers=new Headers({Accept:"text/calendar",[kind==="booking"?"X-Client-Personal-Identity":"X-Live-Identity"]:identity});
   if(session.sessionCookie)headers.set("Cookie",session.sessionCookie);
   const response=await send(new URL(path,origin),{method:"GET",headers,cache:"no-store",credentials:"include",redirect:"error",signal:controller.signal});
   if(!current()||response.status===401||response.status===403)throw Error("CALENDAR_SESSION_CHANGED");
   if(!response.ok||!response.headers.get("content-type")?.toLowerCase().startsWith("text/calendar"))throw Error("CALENDAR_UNAVAILABLE");
   const content=await response.text();
   if(!current())throw Error("CALENDAR_SESSION_CHANGED");
   if(!privateCalendarSnapshotValid(content,kind))throw Error("CALENDAR_INVALID");
   return content;
  })(),new Promise<never>((_,reject)=>{timer=setTimeout(()=>{controller.abort();reject(Error("CALENDAR_TIMEOUT"));},timeoutMS)})]);
 }finally{if(timer!==undefined)clearTimeout(timer);controller.abort();}
}
