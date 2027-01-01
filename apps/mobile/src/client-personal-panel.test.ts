import assert from "node:assert/strict";
import test from "node:test";
import {parseClientPersonalView,reconcilePersonalAppointment} from "../../../packages/contracts/src/client-personal.ts";
test("mobile rejects incomplete personal history and does not infer consultation completion",()=>{
  const bad={identity_id:"123e4567-e89b-42d3-a456-426614174000",as_of:"2026-10-12T12:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},
    upcoming:[],history:[{booking_id:"123e4567-e89b-42d3-a456-426614174001",state:"COMPLETED"}],requests:[]};
  assert.throws(()=>parseClientPersonalView(bad),/PERSONAL_RESPONSE_INVALID/);
});

test("history opens only a provider-completed owned booking, never an unpaid or fabricated result",async()=>{
 const {personalConsultationMayOpen}=await import('../../../packages/contracts/src/client-personal.ts');
 const row={booking_id:"123e4567-e89b-42d3-a456-426614174001",state:"COMPLETED",consultation_state:"COMPLETED",starts_at:"2026-10-12T10:00:00Z",ends_at:"2026-10-12T11:00:00Z",specialist_name:"Specialist",specialist_profession:"PSYCHOLOGIST"} as const;
 assert.equal(personalConsultationMayOpen(row,true),true);assert.equal(personalConsultationMayOpen(row,false),false);
 assert.equal(personalConsultationMayOpen({...row,consultation_state:"TECHNICAL_FAILURE"},true),false);
 assert.equal(personalConsultationMayOpen({...row,booking_id:"not-uuid"},true),false);
 assert.equal(personalConsultationMayOpen({...row,state:"HELD"},false),false);
 assert.equal(personalConsultationMayOpen({...row,state:"CONFIRMED",consultation_state:"READY"},false),true);
});

test("signed current appointment changes exactly its time without destroying history or draft context",()=>{
 const id="123e4567-e89b-42d3-a456-426614174001",other="123e4567-e89b-42d3-a456-426614174003";
 const row={booking_id:id,state:"CONFIRMED" as const,starts_at:"2027-01-03T10:00:00Z",ends_at:"2027-01-03T11:00:00Z",specialist_name:"Specialist",specialist_profession:"PSYCHOLOGIST"};
 const view=parseClientPersonalView({identity_id:"123e4567-e89b-42d3-a456-426614174000",as_of:"2026-12-24T12:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[row,{...row,booking_id:other}],history:[],requests:[]});
 const moved={booking_id:id,state:"CONFIRMED" as const,starts_at:"2027-01-04T10:00:00Z",ends_at:"2027-01-04T11:00:00Z"};
 const result=reconcilePersonalAppointment(view,moved);
 assert.equal(result.upcoming[1].booking_id,id);assert.equal(result.upcoming[1].starts_at,moved.starts_at);
 assert.equal(result.upcoming[0],view.upcoming[1]);assert.equal(result.preferences,view.preferences);assert.equal(result.history,view.history);assert.equal(result.requests,view.requests);
 assert.equal(reconcilePersonalAppointment(view,{...moved,booking_id:"123e4567-e89b-42d3-a456-426614174004"}),view);
 assert.equal(reconcilePersonalAppointment(view,{...moved,state:"CANCELLED"}),view);
});

test("native personal history distinguishes verified refund notice from provider delivery",async()=>{
 const {consultationPurchaseSummary}=await import("../../../packages/contracts/src/client-personal.ts");
 const row={booking_id:"123e4567-e89b-42d3-a456-426614174001",state:"CANCELLED",starts_at:"2026-10-12T10:00:00Z",ends_at:"2026-10-12T11:00:00Z",specialist_name:"Specialist",specialist_profession:"PSYCHOLOGIST",order_id:"123e4567-e89b-42d3-a456-426614174002",consultation_purchase:{amount_minor:190000,currency:"RUB",attempt_state:"SUCCEEDED",payment_verified:true,refund_state:"SUCCEEDED",refund_verified_minor:190000,requires_reconciliation:false,refund_notification_state:"INTENT_CREATED_TRANSPORT_BLOCKED"}};
 const view={identity_id:"123e4567-e89b-42d3-a456-426614174000",as_of:"2026-10-12T12:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[row],requests:[]};
 const purchase=parseClientPersonalView(view).history[0].consultation_purchase!;
 assert.match(consultationPurchaseSummary(purchase).join(" "),/внешняя доставка не подключена/);
 assert.throws(()=>parseClientPersonalView({...view,history:[{...row,consultation_purchase:{...row.consultation_purchase,refund_notification_state:"DELIVERED"}}]}),/INVALID/);
});

 test("history pagination shares exact owner, cursor and ordering; stale pages cannot replace facts",async()=>{
 const {mergeHistoryPage}=await import("../../../packages/contracts/src/client-personal.ts");
 const owner="123e4567-e89b-42d3-a456-426614174000";
 const row=(id:string,day:string)=>({booking_id:id,state:"CANCELLED" as const,starts_at:day+"T10:00:00Z",ends_at:day+"T11:00:00Z",specialist_name:"Synthetic",specialist_profession:"PSYCHOLOGIST"});
 const a=row("123e4567-e89b-42d3-a456-426614174010","2026-10-10"),b=row("123e4567-e89b-42d3-a456-426614174009","2026-10-09"),c=row("123e4567-e89b-42d3-a456-426614174008","2026-10-09");
 const first=parseClientPersonalView({identity_id:owner,as_of:"2026-10-12T10:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[a],requests:[],next_history_cursor:"old"});
 const page={...first,history:[b,c],next_history_cursor:undefined};
 assert.deepEqual(mergeHistoryPage(first,page,"old").history,[a,b,c]);
 for(const invalid of [{...page,history:[a]},{...page,history:[c,b]},{...page,history:[b,b]},{...page,next_history_cursor:"old"},{...page,history:[],next_history_cursor:"new"}])assert.throws(()=>mergeHistoryPage(first,invalid,"old"),/PERSONAL_HISTORY_CHANGED/);
 assert.throws(()=>mergeHistoryPage(first,page,"other"),/PERSONAL_HISTORY_CHANGED/);
 assert.throws(()=>mergeHistoryPage(first,{...page,identity_id:"123e4567-e89b-42d3-a456-426614174099"},"old"),/SESSION_CHANGED/);
});


test("confirmed feedback reconciles only exact completed history row, leaving pagination intact",async()=>{
 const {reconcilePersonalCheckIn}=await import("../../../packages/contracts/src/client-personal.ts");
 const owner="123e4567-e89b-42d3-a456-426614174000",id="123e4567-e89b-42d3-a456-426614174001";
 const row={booking_id:id,state:"COMPLETED" as const,consultation_state:"COMPLETED" as const,starts_at:"2026-10-12T10:00:00Z",ends_at:"2026-10-12T11:00:00Z",specialist_name:"Specialist",specialist_profession:"PSYCHOLOGIST"};
 const other={...row,booking_id:"123e4567-e89b-42d3-a456-426614174002",state:"CANCELLED" as const};
 const view=parseClientPersonalView({identity_id:owner,as_of:"2026-12-24T12:00:00Z",preferences:{display_name:"",locale:"ru",time_zone:"UTC"},upcoming:[],history:[other,row],requests:[],next_history_cursor:"older"});
 const receipt={booking_id:id,progress_code:"UNSURE" as const,match_satisfaction:4,recorded_at:"2026-12-24T12:00:00Z"};
 const result=reconcilePersonalCheckIn(view,owner,receipt);
 assert.equal(result.history[1].client_progress,"UNSURE");assert.equal(result.history[1].match_satisfaction,4);
 assert.equal(result.history[0],view.history[0]);assert.equal(result.next_history_cursor,"older");assert.equal(result.preferences,view.preferences);assert.equal(result.upcoming,view.upcoming);assert.equal(result.requests,view.requests);
 assert.equal(reconcilePersonalCheckIn(view,"foreign",receipt),view);
 assert.equal(reconcilePersonalCheckIn(view,owner,{...receipt,booking_id:other.booking_id}),view);
 assert.equal(reconcilePersonalCheckIn(view,owner,{...receipt,match_satisfaction:6}),view);
 assert.equal(reconcilePersonalCheckIn(result,owner,{...receipt,match_satisfaction:5}),result);
});


test("personal appointment chronology uses the confirmed profile zone and distinguishes repeated DST hours",async()=>{
 const {personalDateTime}=await import("../../../packages/contracts/src/client-personal.ts");
 const first=personalDateTime("2027-10-31T00:30:00Z","Europe/Amsterdam"),second=personalDateTime("2027-10-31T01:30:00Z","Europe/Amsterdam");
 assert.match(first,/02:30.*Europe\/Amsterdam, GMT\+02:00/);
 assert.match(second,/02:30.*Europe\/Amsterdam, GMT\+01:00/);
 assert.notEqual(first,second);
 assert.match(personalDateTime("2027-10-31T01:50:00Z","Europe/Amsterdam"),/02:50.*GMT\+01:00/);
 assert.match(personalDateTime("2027-10-31T01:30:00Z","Europe/Moscow"),/04:30.*GMT\+03:00/);
 assert.equal(personalDateTime("2027-10-31T01:30:00Z","not-a-zone"),"2027-10-31 01:30 (UTC)");
 assert.equal(personalDateTime("invalid","Europe/Amsterdam"),"Дата и время не подтверждены");
});


test("confirmed preference receipt preserves selected personal facts and loaded pages, only same owner",async()=>{
 const {reconcilePersonalPreferences}=await import("../../../packages/contracts/src/client-personal.ts");
 const owner="123e4567-e89b-42d3-a456-426614174000",active="123e4567-e89b-42d3-a456-426614174001",old="123e4567-e89b-42d3-a456-426614174002";
 const row={booking_id:active,state:"CONFIRMED" as const,consultation_state:"IN_PROGRESS" as const,starts_at:"2027-01-03T10:00:00Z",ends_at:"2027-01-03T11:00:00Z",specialist_name:"Synthetic",specialist_profession:"PSYCHOLOGIST"};
 const view=parseClientPersonalView({identity_id:owner,as_of:"2026-12-24T12:00:00Z",preferences:{display_name:"Old",locale:"ru",time_zone:"UTC"},upcoming:[row],history:[{...row,booking_id:old,state:"COMPLETED",consultation_state:"COMPLETED",client_progress:"UNSURE"}],requests:[],next_history_cursor:"older",next_upcoming_cursor:"next"});
 const receipt={display_name:"Confirmed",locale:"ru" as const,time_zone:"UTC",updated_at:"2026-12-24T12:00:01Z"};
 const result=reconcilePersonalPreferences(view,owner,receipt);
 assert.equal(result.preferences,receipt);assert.equal(result.upcoming,view.upcoming);assert.equal(result.history,view.history);assert.equal(result.requests,view.requests);
 assert.equal(result.as_of,view.as_of);assert.equal(result.next_history_cursor,"older");assert.equal(result.next_upcoming_cursor,"next");
 assert.equal(reconcilePersonalPreferences(view,"123e4567-e89b-42d3-a456-426614174099",receipt),view);
});
