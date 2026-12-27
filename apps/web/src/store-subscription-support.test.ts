import test from "node:test";
import assert from "node:assert/strict";
import {requireStoreObservationPage} from "../../../packages/contracts/src/store-subscription-observation-page.ts";
import {requireStoreSubscriptionOperatorReadback} from "../../../packages/contracts/src/store-subscription-operator-readback.ts";
const owner="00000000-0000-4000-8000-000000000001",id="00000000-0000-4000-8000-000000000002",event="00000000-0000-4000-8000-000000000003",date="2026-12-27T09:00:00Z";
test("owner timeline rejects wrong entitlement, foreign owner, duplicate/current historical rows",()=>{
 const page={identity_id:owner,entitlement_id:id,access_state:"REVOKED",observed_at:date,items:[{event_id:event,occurred_at:date,state_after:"REVOKED",current:true}]};
 assert.equal(requireStoreObservationPage(page,owner,id).items.length,1);
 for(const bad of [{...page,identity_id:id},{...page,entitlement_id:owner},{...page,items:[...page.items,...page.items]},{...page,next_cursor:event},{...page,items:[{...page.items[0],state_after:"GRACE"}]}])assert.throws(()=>requireStoreObservationPage(bad,owner,id));
 assert.throws(()=>requireStoreObservationPage(page,owner,id,event));
 assert.throws(()=>requireStoreObservationPage(page,owner,id,owner));
});
test("support cannot infer renewal from legacy or contradict original receipt",()=>{
 const row={operator_identity_id:owner,entitlement_id:id,original_order_id:event,store_method:"APPLE_IAP",observed_at:date,original_capture_proof:"SIGNED_ORIGINAL_CAPTURE",original_captured_minor:10000,original_currency:"RUB",original_verified_at:date,effective_access_state:"ACTIVE",subject_restricted:false,latest_evidence:"LEGACY_LOCAL_RECORD",latest_event_type:"RENEWAL",latest_event_at:date,last_domain_sequence:"12",last_transport_sequence:"17",next_expected_transport_sequence:"18",signed_applied_observations:10,signed_stale_observations:2,deferred_receipts:0,renewal_evidence:"NOT_CONFIGURED",period_end_known:false};
 assert.equal(requireStoreSubscriptionOperatorReadback(row,id,owner).renewal_evidence,"NOT_CONFIGURED");
 for(const bad of [{...row,renewal_evidence:"CONFIRMED"},{...row,latest_evidence:"SIGNED_NONFINANCIAL_OBSERVATION"},{...row,original_captured_minor:undefined},{...row,operator_identity_id:id},{...row,next_expected_transport_sequence:"19"},{...row,period_end_known:true}])assert.throws(()=>requireStoreSubscriptionOperatorReadback(bad,id,owner));
});
