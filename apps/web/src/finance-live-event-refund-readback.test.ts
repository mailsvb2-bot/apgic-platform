import test from "node:test";
import assert from "node:assert/strict";
import {isLiveEventRefundReadback} from "../../../packages/contracts/src/live-event-refund-readback.ts";
const actor="00000000-0000-4000-8000-000000000001",id="00000000-0000-4000-8000-000000000002",other="00000000-0000-4000-8000-000000000003",date="2026-12-27T09:00:00Z";
const base={operator_identity_id:actor,refund_id:id,order_id:other,attempt_id:other,event_id:other,hold_id:other,refund_state:"SENT",policy:"live-event-late-capture-v1",amount_minor:52000,currency:"RUB",observed_at:date,captured_minor:52000,refund_proof:"NOT_PROVEN",observation_status:"BANK_REFUNDED_AT_OBSERVATION",bank_observed_refunded_at:date};
test("stored bank REFUNDED observation never substitutes for a signed reversal",()=>{
 assert.ok(isLiveEventRefundReadback(base,id,actor));
 assert.ok(isLiveEventRefundReadback({...base,refund_proof:"SIGNED_RECOVERY_QUEUED",recovery_received_at:date},id,actor));
 for(const bad of [{...base,verified_refund_minor:52000},{...base,refund_state:"SUCCEEDED"},{...base,refund_proof:"SIGNED_RECOVERY_QUEUED"},{...base,bank_observed_refunded_at:undefined},{...base,observation_status:"CHECK_SCHEDULED"}])assert.equal(isLiveEventRefundReadback(bad,id,actor),false);
});
test("confirmed original full reversal requires exact identity, refund ID and amount",()=>{
 const confirmed={...base,refund_state:"SUCCEEDED",refund_proof:"SIGNED_REFUND_RECORDED",verified_refund_minor:52000,verified_refund_at:date};
 assert.ok(isLiveEventRefundReadback(confirmed,id,actor));
 for(const bad of [{...confirmed,operator_identity_id:other},{...confirmed,refund_id:other},{...confirmed,verified_refund_minor:51999},{...confirmed,captured_minor:undefined},{...confirmed,verified_refund_at:undefined},{...confirmed,hold_id:"malformed"},{...confirmed,policy:"academy"}])assert.equal(isLiveEventRefundReadback(bad,id,actor),false);
});
