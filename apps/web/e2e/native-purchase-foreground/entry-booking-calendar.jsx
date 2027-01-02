import React from "react";
import {createRoot} from "react-dom/client";
import NativeReschedulePanel from "../../../mobile/src/native-reschedule-panel.tsx";
const W=window,owner="00000000-0000-4000-8000-000000000001",other="00000000-0000-4000-8000-000000000002",id="00000000-0000-4000-8000-000000000010";
const start="2099-01-01T09:00:00Z",end="2099-01-01T10:00:00Z";
const booking={booking_id:id,state:"CONFIRMED",starts_at:start,ends_at:end};
const body=["BEGIN:VCALENDAR","VERSION:2.0","PRODID:-//APGIC//Booking Export//RU","CALSCALE:GREGORIAN","BEGIN:VEVENT","UID:0123456789abcdef0123456789abcdef@apgic.ru","SEQUENCE:0","DTSTAMP:20981201T080000Z","LAST-MODIFIED:20981201T080000Z","DTSTART:20990101T090000Z","DTEND:20990101T100000Z","SUMMARY:Встреча","CLASS:PRIVATE","STATUS:CONFIRMED","END:VEVENT","END:VCALENDAR",""].join("\r\n");
W.opened=[];W.mode="valid";W.lost=0;W.onTestOpenURL=async url=>{W.opened.push(url)};
W.fetch=async(input,init)=>{
 const path=new URL(String(input)).pathname;
 if(init?.method&&init.method!=="GET")throw Error("unexpected mutation");
 if(init?.cache!=="no-store"||new Headers(init?.headers).get("Cookie")!=="signed=fixture")throw Error("missing scope");
 if(path==="/v1/bookings/"+id+"/reschedule-requests")return Response.json({booking,requests:[]});
 if(path==="/v1/client/personal"){
  return Response.json({identity_id:W.mode==="foreign"?other:owner,as_of:"2098-12-01T08:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]});
 }
 if(path==="/v1/bookings/"+id+"/calendar.ics"){
  if(new Headers(init?.headers).get("X-Client-Personal-Identity")!==owner||init.redirect!=="error")throw Error("missing exact snapshot fence");
  return new Response(W.mode==="invalid"?body.replace("SUMMARY:Встреча","SUMMARY:Invalid"):body,{headers:{"Content-Type":"text/calendar"}});
 }
 return new Response(null,{status:404});
};
createRoot(document.getElementById("root")).render(<NativeReschedulePanel expectedIdentity={owner} bookingID={id} baseURL="https://apgic.ru" sessionCookie="signed=fixture" startsAt={start} endsAt={end} onChanged={()=>{}} onSessionLost={()=>W.lost++}/>);
