import {test} from "node:test";
import {strict as assert} from "node:assert";
import {requireStoreSubscriptionHistory,subscriptionHistoryPage,subscriptionHistoryPath} from "../../../packages/contracts/src/store-subscription-history.ts";
const id="00000000-0000-4000-8000-000000000001";
const timestamp="2026-12-25T13:00:00Z";
const item={entitlement_id:id,product_ref:"catalog/subscription",access_state:"HOLD",access_allowed:false,purchase_recorded_at:timestamp,period_end_known:false,management:{entitlement_id:id,action:"MANAGE_EXTERNALLY",management_target:"https://apps.apple.com/account/subscriptions",billing_cancelled_by_apgic:false,reason_code:"EXTERNAL_STORE_MANAGEMENT_AVAILABLE"}};
const owner="00000000-0000-4000-8000-000000000002";
const page={identity_id:owner,scope:"EXTERNAL_STORE_SUBSCRIPTIONS",observed_at:timestamp,items:[item]};
test("store subscription HOLD denies access without claiming cancellation or date",()=>{assert.equal(requireStoreSubscriptionHistory(page,20).items[0].access_allowed,false)});
test("rejects contradictory state, guessed expiry, arbitrary destinations and fake cancellation",()=>{
 for(const bad of [{...item,access_allowed:true},{...item,period_end_known:true},{...item,management:{...item.management,management_target:"https://example.test/"}},{...item,management:{...item.management,billing_cancelled_by_apgic:true}},{...item,access_state:"UNVERIFIED"}]){
  assert.throws(()=>requireStoreSubscriptionHistory({...page,items:[bad]},20));
 }
});

test("owner is required and session mismatch is distinct from local provider read failure",()=>{
 const ok=(value:unknown)=>({status:200,ok:true,value});
 assert.equal(subscriptionHistoryPage(ok(page),owner).identity_id,owner);
 assert.throws(()=>subscriptionHistoryPage(ok({...page,identity_id:id}),owner),/SUBSCRIPTION_SESSION_CHANGED/);
 assert.throws(()=>subscriptionHistoryPage(ok({...page,identity_id:undefined}),owner),/SUBSCRIPTION_HISTORY_INVALID/);
 for(const status of [401,403])assert.throws(()=>subscriptionHistoryPage({status,ok:false,value:null},owner),/SUBSCRIPTION_SESSION_CHANGED/);
 assert.throws(()=>subscriptionHistoryPage({status:503,ok:false,value:null},owner),/SUBSCRIPTION_HISTORY_UNAVAILABLE/);
 assert.equal(subscriptionHistoryPath(id),"/v1/finance/subscriptions?limit=20&after="+id);
 assert.throws(()=>subscriptionHistoryPath("foreign/path"),/SUBSCRIPTION_HISTORY_INVALID/);
});
test("signed lifecycle notice is current, not payment or transport delivery proof",()=>{
 const valid={...item,provider_observed_at:timestamp,lifecycle_notice:{purpose:"STORE_SUBSCRIPTION_HOLD",created_at:timestamp,state:"TRANSPORT_NOT_CONFIGURED"}};
 assert.equal(requireStoreSubscriptionHistory({...page,items:[valid]},20).items[0].lifecycle_notice?.state,"TRANSPORT_NOT_CONFIGURED");
 for(const bad of [{...valid,lifecycle_notice:{...valid.lifecycle_notice,state:"DELIVERED"}},{...valid,lifecycle_notice:{...valid.lifecycle_notice,purpose:"STORE_SUBSCRIPTION_EXPIRED"}},{...valid,provider_observed_at:undefined},{...valid,lifecycle_notice:{...valid.lifecycle_notice,created_at:"invalid"}},{...valid,access_state:"ACTIVE",access_allowed:true}]){
  assert.throws(()=>requireStoreSubscriptionHistory({...page,items:[bad]},20));
 }
});
