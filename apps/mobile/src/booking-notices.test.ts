import test from "node:test";
import assert from "node:assert/strict";
import {bookingNoticeDeliveryLines,parseBookingNotices,bookingNoticeHistoryRequest} from "../../../packages/contracts/src/booking-notices.ts";
import {readPersonalBookingScope,readPersonalSessionJSON} from "./client-personal-session.ts";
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

test("signed notice history and known-owner recheck deny redirects and foreign snapshot",async()=>{
 const session={baseURL:"http://127.0.0.1:43113",sessionCookie:"__Host-apgic_session=synthetic"};
 const request=bookingNoticeHistoryRequest("CLIENT",identity);
 assert.equal(request.path,"/v1/client/booking-notices/history?role=CLIENT");
 const noticeSend:typeof fetch=async(url,init)=>{
  assert.equal(new URL(String(url)).pathname,"/v1/client/booking-notices/history");
  assert.equal(init?.redirect,"error");assert.equal(new Headers(init?.headers).get("X-Booking-Notice-Identity"),identity);
  return new Response(null,{status:307,headers:{Location:"/v1/client/booking-notices"}});
 };
 assert.equal((await readPersonalSessionJSON(session,request.path,request.init,()=>true,noticeSend)).status,307);
 const view={identity_id:identity,as_of:notice.created_at,preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[],requests:[]};
 const ownerSend=(returned:string):typeof fetch=>async(url,init)=>{
  assert.equal(new URL(String(url)).pathname,"/v1/client/personal");
  assert.equal(init?.redirect,"error");assert.equal(new Headers(init?.headers).get("X-Client-Personal-Identity"),identity);
  return new Response(JSON.stringify({...view,identity_id:returned}),{status:200,headers:{"Content-Type":"application/json"}});
 };
 assert.equal((await readPersonalBookingScope(session,()=>true,ownerSend(identity),5000,identity)).identity_id,identity);
 await assert.rejects(readPersonalBookingScope(session,()=>true,ownerSend(notice.booking_id),5000,identity),/PERSONAL_SCOPE_SESSION_LOST/);
});
test("role-scoped booking and historical waitlist page validates exact next cursor",async()=>{
 const {parseBookingNoticeHistory,bookingNoticeHistoryPath,bookingNoticeHistorySubject,bookingNoticeHistoryTitle,bookingNoticeHistoryDeliveryLines}=await import("../../../packages/contracts/src/booking-notices.ts");
 const id=(n:number)=>"10000000-0000-0000-0000-"+String(n).padStart(12,"0");
 const make=(i:number)=>({notice_id:id(i+100),subject_id:id(i+200),subject_kind:"WAITLIST",purpose:"WAITLIST_AVAILABLE",recipient_role:"CLIENT",created_at:notice.created_at,deliveries:[]});
 const rows=Array.from({length:50},(_,i)=>make(i));
 const value={identity_id:identity,role:"CLIENT",items:rows,next_cursor:rows.at(-1)!.notice_id};
 const parsed=parseBookingNoticeHistory(value,identity,"CLIENT");
 assert.equal(bookingNoticeHistoryPath("CLIENT",parsed.next_cursor),"/v1/client/booking-notices/history?role=CLIENT&after="+parsed.next_cursor);
 assert.match(bookingNoticeHistoryTitle(parsed.items[0]),/Ранее найдено/);
 assert.match(bookingNoticeHistorySubject(parsed.items[0]),/Наличие времени сейчас не подтверждено/);
 assert.match(bookingNoticeHistoryDeliveryLines(parsed.items[0])[0],/Подтверждения внешней доставки нет/);
 assert.throws(()=>parseBookingNoticeHistory(value,identity,"SPECIALIST"));
 assert.throws(()=>parseBookingNoticeHistory(value,notice.booking_id,"CLIENT"));
 assert.throws(()=>parseBookingNoticeHistory({...value,next_cursor:rows[0].notice_id},identity,"CLIENT"));
 assert.throws(()=>parseBookingNoticeHistory(value,identity,"CLIENT",rows[0].notice_id));
 assert.throws(()=>parseBookingNoticeHistory({...value,items:[...rows.slice(0,49),rows[0]]},identity,"CLIENT"));
 assert.throws(()=>parseBookingNoticeHistory({...value,items:[{...rows[0],endpoint:"private"}],next_cursor:undefined},identity,"CLIENT"));
 const seller={...rows[0],subject_kind:"BOOKING",purpose:"BOOKING_CANCELLED_SPECIALIST",recipient_role:"SPECIALIST"};
 assert.equal(parseBookingNoticeHistory({identity_id:identity,role:"SPECIALIST",items:[seller]},identity,"SPECIALIST").items[0].notice_id,seller.notice_id);
 assert.equal(bookingNoticeHistoryDeliveryLines({...parsed.items[0],deliveries:[{channel:"EMAIL",state:"SENT",count:1}]} as typeof parsed.items[number])[0].includes("доставка не подтверждена"),true);
});
