import assert from "node:assert/strict";
import test from "node:test";
import {bookingCalendarDownloadPath,bookingCalendarPagePath} from "../../../packages/contracts/src/booking-calendar-export.ts";

test("calendar browser handoff sends only a canonical booking reference and no credentials",()=>{
 const id="123E4567-E89B-42D3-A456-426614174001";
 assert.equal(bookingCalendarPagePath(id),"/bookings/"+id.toLowerCase()+"/calendar");
 assert.equal(bookingCalendarDownloadPath(id),"/v1/bookings/"+id.toLowerCase()+"/calendar.ics");
 for(const bad of ["https://example.com/",id+"?token=bad",id+"/../admin",id+"#token",""]){
  assert.throws(()=>bookingCalendarPagePath(bad));assert.throws(()=>bookingCalendarDownloadPath(bad));
 }
});
