import test from "node:test";
import assert from "node:assert/strict";
import {readReservations,readReservationPage,withdrawReservation,requireReservation,type ReservationWithdrawal} from "../../../packages/contracts/src/reservation-withdrawal.ts";
const hold="00000000-0000-4000-8000-000000000001",booking="00000000-0000-4000-8000-000000000002",time="2026-12-26T12:00:00Z";
const row:ReservationWithdrawal={hold_id:hold,booking_id:booking,booking_materialized:false,state:"HELD",starts_at:time,expires_at:time,can_withdraw:true,reason:"NO_ORDER",revision:"a".repeat(64)};
test("withdrawal requires exact durable terminal receipt and never trusts a paid preview",async()=>{
 const terminal:ReservationWithdrawal={...row,state:"CANCELLED",can_withdraw:false,reason:"TERMINAL",revision:"b".repeat(64)};
 let calls=0;
 const verified=await withdrawReservation(async(_path,init)=>{calls++;if(init?.method==="POST")assert.deepEqual(JSON.parse(String(init.body)),{revision:row.revision});return {ok:true,status:200,value:terminal}},row);
 assert.equal(verified.state,"CANCELLED");assert.equal(calls,2);
 await assert.rejects(withdrawReservation(async()=>({ok:true,status:200,value:row}),row),/RESERVATION_INVALID/);
 await assert.rejects(withdrawReservation(async()=>({ok:true,status:200,value:terminal}),{...row,can_withdraw:false}),/RESERVATION_CHANGED/);
 assert.throws(()=>requireReservation({...row,state:"CONFIRMED"}));
 await assert.rejects(readReservations(async()=>({ok:true,status:200,value:{identity_id:booking,items:[row,row]}})),/RESERVATION_INVALID/);
});


test("reservation continuation binds current owner and exact last item; legacy cap is not complete",async()=>{
 const rows=Array.from({length:50},(_,i)=>({...row,hold_id:`00000000-0000-4000-8000-${(i+10).toString(16).padStart(12,"0")}`}));
 const cursor=rows[49].hold_id+"."+"a".repeat(64);
 const response=(value:unknown)=>({ok:true,status:200,value});
 const first=await readReservationPage(async()=>response({identity_id:booking,items:rows,next_cursor:cursor}),booking);
 assert.equal(first.nextCursor,cursor);assert.equal(first.complete,false);
 const next=await readReservationPage(async path=>{assert.equal(path,"/v1/client/reservations?after="+cursor);return response({identity_id:booking,items:[row],next_cursor:""})},booking,cursor);
 assert.equal(next.complete,true);assert.equal(next.items[0].hold_id,hold);
 await assert.rejects(readReservationPage(async()=>response({identity_id:hold,items:[row],next_cursor:""}),booking,cursor),/RESERVATION_INVALID/);
 await assert.rejects(readReservationPage(async()=>response({identity_id:booking,items:rows,next_cursor:hold+"."+"a".repeat(64)}),booking),/RESERVATION_INVALID/);
 await assert.rejects(readReservationPage(async()=>response({identity_id:booking,items:[rows[49]],next_cursor:""}),booking,cursor),/RESERVATION_INVALID/);
 assert.equal((await readReservationPage(async()=>response({identity_id:booking,items:rows}),booking)).complete,false);
});
