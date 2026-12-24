import assert from "node:assert/strict";
import test from "node:test";
import {parseClientPersonalView} from "../../../packages/contracts/src/client-personal.ts";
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
