import test from "node:test";
import assert from "node:assert/strict";
import {readReservations,withdrawReservation,requireReservation,type ReservationWithdrawal} from "../../../packages/contracts/src/reservation-withdrawal.ts";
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
