import {test} from "node:test";
import {strict as assert} from "node:assert";
import {requireStoreSubscriptionHistory} from "../../../packages/contracts/src/store-subscription-history.ts";
const id="00000000-0000-4000-8000-000000000001";
const timestamp="2026-12-25T13:00:00Z";
const item={entitlement_id:id,product_ref:"catalog/subscription",access_state:"HOLD",access_allowed:false,purchase_recorded_at:timestamp,period_end_known:false,management:{entitlement_id:id,action:"MANAGE_EXTERNALLY",management_target:"https://apps.apple.com/account/subscriptions",billing_cancelled_by_apgic:false,reason_code:"EXTERNAL_STORE_MANAGEMENT_AVAILABLE"}};
const page={scope:"EXTERNAL_STORE_SUBSCRIPTIONS",observed_at:timestamp,items:[item]};
test("store subscription HOLD denies access without claiming cancellation or date",()=>{assert.equal(requireStoreSubscriptionHistory(page,20).items[0].access_allowed,false)});
test("rejects contradictory state, guessed expiry, arbitrary destinations and fake cancellation",()=>{
 for(const bad of [{...item,access_allowed:true},{...item,period_end_known:true},{...item,management:{...item.management,management_target:"https://example.test/"}},{...item,management:{...item.management,billing_cancelled_by_apgic:true}},{...item,access_state:"UNVERIFIED"}]){
  assert.throws(()=>requireStoreSubscriptionHistory({...page,items:[bad]},20));
 }
});
