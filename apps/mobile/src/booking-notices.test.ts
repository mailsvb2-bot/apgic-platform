import test from "node:test";
import assert from "node:assert/strict";
import {bookingNoticeDeliveryLines,parseBookingNotices} from "../../../packages/contracts/src/booking-notices.ts";
const identity="10000000-0000-0000-0000-000000000001";
const notice={notice_id:"10000000-0000-0000-0000-000000000002",booking_id:"10000000-0000-0000-0000-000000000003",created_at:"2026-12-26T00:00:00Z",purpose:"BOOKING_CONFIRMED",recipient_role:"CLIENT",deliveries:[]};
const page={identity_id:identity,items:[notice],truncated:false};
test("booking notice distinguishes intent, provider acceptance and confirmed delivery",()=>{
 const pending=parseBookingNotices(page,identity);
 assert.match(bookingNoticeDeliveryLines(pending.items[0])[0],/Подтверждения внешней доставки нет/);
 const confirmed=parseBookingNotices({...page,items:[{...notice,deliveries:[{channel:"EMAIL",state:"SENT",count:1},{channel:"EMAIL",state:"DELIVERED",count:1}]}]},identity);
 assert.match(bookingNoticeDeliveryLines(confirmed.items[0])[0],/доставка не подтверждена/);
 assert.match(bookingNoticeDeliveryLines(confirmed.items[0])[1],/Доставка подтверждена/);
});
test("booking notice fails closed on identity and unsupported payload",()=>{
 assert.throws(()=>parseBookingNotices(page,notice.booking_id));
 assert.throws(()=>parseBookingNotices({...page,truncated:true},identity));
 assert.throws(()=>parseBookingNotices({...page,items:[{...notice,recipient_role:"SPECIALIST"}]},identity));
 assert.throws(()=>parseBookingNotices({...page,items:[{...notice,endpoint_ref:"private"}]},identity));
});
