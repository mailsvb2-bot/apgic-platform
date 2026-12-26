const validBookingID=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
export function bookingCalendarPagePath(id:string):string{
 if(!validBookingID.test(id))throw Error("BOOKING_CALENDAR_ID_INVALID");
 return "/bookings/"+id.toLowerCase()+"/calendar";
}
export function bookingCalendarDownloadPath(id:string):string{
 return "/v1"+bookingCalendarPagePath(id)+".ics";
}

export function liveEventCalendarPagePath(id:string):string{
 if(!validBookingID.test(id))throw Error("LIVE_EVENT_CALENDAR_ID_INVALID");
 return "/live-events/"+id.toLowerCase()+"/calendar";
}
export function liveEventCalendarDownloadPath(id:string):string{return "/v1"+liveEventCalendarPagePath(id)+".ics";}
export function liveCalendarAvailable(eventState:string,registrationState:string,confirmed:boolean,endsAt?:string,now=Date.now()):boolean{
 return confirmed&&registrationState==="REGISTERED"&&["PUBLISHED","LIVE"].includes(eventState)&&
  (endsAt===undefined||Number.isFinite(Date.parse(endsAt))&&Date.parse(endsAt)>now);
}
// Calendar owner emits only neutral time/UID metadata, never URL, attendee,
// description, payment data, or other calendar instructions.
export function privateCalendarSnapshotValid(content:unknown,kind:"booking"|"live-event"):content is string{
 if(typeof content!=="string"||content.length>2048)return false;
 const lines=content.split("\r\n"),utc=/^\d{8}T\d{6}Z$/;
 if(lines.length!==17||lines[0]!=="BEGIN:VCALENDAR"||lines[1]!=="VERSION:2.0"||lines[2]!=="PRODID:-//APGIC//"+(kind==="booking"?"Booking Export":"Live Event Export")+"//RU"||lines[3]!=="CALSCALE:GREGORIAN"||lines[4]!=="BEGIN:VEVENT"||!/^UID:[a-f0-9]{32}@apgic\.ru$/.test(lines[5])||!/^SEQUENCE:\d{1,10}$/.test(lines[6])||!lines[7].startsWith("DTSTAMP:")||!utc.test(lines[7].slice(8))||!lines[8].startsWith("LAST-MODIFIED:")||!utc.test(lines[8].slice(14))||!lines[9].startsWith("DTSTART:")||!utc.test(lines[9].slice(8))||!lines[10].startsWith("DTEND:")||!utc.test(lines[10].slice(6))||lines[9].slice(8)>=lines[10].slice(6)||lines[11]!=="SUMMARY:Встреча"||lines[12]!=="CLASS:PRIVATE"||lines[13]!=="STATUS:CONFIRMED"||lines[14]!=="END:VEVENT"||lines[15]!=="END:VCALENDAR"||lines[16]!=="")return false;
 return true;
}
