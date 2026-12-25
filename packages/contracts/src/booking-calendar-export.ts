const validBookingID=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
export function bookingCalendarPagePath(id:string):string{
 if(!validBookingID.test(id))throw Error("BOOKING_CALENDAR_ID_INVALID");
 return "/bookings/"+id.toLowerCase()+"/calendar";
}
export function bookingCalendarDownloadPath(id:string):string{
 return "/v1"+bookingCalendarPagePath(id)+".ics";
}
