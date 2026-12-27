import {test} from "node:test";
import {strict as assert} from "node:assert";
import {requireStoreSubscriptionHistory,subscriptionHistoryPage,subscriptionHistoryPath,requireSubscriptionManagementTarget} from "../../../packages/contracts/src/store-subscription-history.ts";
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

test("verified revocation denies access and management requires the exact fresh owner row",()=>{
 const revoked={...item,access_state:"REVOKED",provider_observed_at:timestamp,lifecycle_notice:{purpose:"STORE_SUBSCRIPTION_REVOKED",created_at:timestamp,state:"TRANSPORT_NOT_CONFIGURED"}};
 const accepted=requireStoreSubscriptionHistory({...page,items:[revoked]},20,owner);
 assert.equal(accepted.items[0].access_allowed,false);
 assert.equal(accepted.items[0].lifecycle_notice?.purpose,"STORE_SUBSCRIPTION_REVOKED");
 assert.equal(requireSubscriptionManagementTarget(accepted,id,item.management.management_target),item.management.management_target);
 assert.throws(()=>requireSubscriptionManagementTarget({...accepted,items:[]},id,item.management.management_target),/ENTITLEMENT_MANAGEMENT_CHANGED/);
 assert.throws(()=>requireSubscriptionManagementTarget(accepted,id,"https://play.google.com/store/account/subscriptions"),/ENTITLEMENT_MANAGEMENT_CHANGED/);
 assert.throws(()=>requireStoreSubscriptionHistory({...page,items:[{...revoked,access_allowed:true}]},20,owner));
 assert.throws(()=>requireStoreSubscriptionHistory({...page,items:[{...revoked,lifecycle_notice:{...revoked.lifecycle_notice,purpose:"STORE_SUBSCRIPTION_EXPIRED"}}]},20,owner));
});

test("signed recovery timeline never promotes a stale observation or financial result",()=>{
 const event={event_id:id,occurred_at:timestamp,state_after:"HOLD",current:true};
 const valid={...item,provider_observed_at:timestamp,lifecycle_notice:{purpose:"STORE_SUBSCRIPTION_HOLD",created_at:timestamp,state:"TRANSPORT_NOT_CONFIGURED"},observation_history:{items:[event,{...event,event_id:owner,state_after:"GRACE",current:false}],truncated:false}};
 assert.equal(requireStoreSubscriptionHistory({...page,items:[valid]},20).items[0].observation_history?.items.length,2);
 for(const history of [{items:[event,event],truncated:false},{items:[{...event,state_after:"ACTIVE"}],truncated:false},{items:[{...event,current:false}],truncated:false},{items:[event,{...event,event_id:owner}],truncated:false},{items:[event],truncated:true}]){
  assert.throws(()=>requireStoreSubscriptionHistory({...page,items:[{...valid,observation_history:history}]},20));
 }
 const historical={...item,observation_history:{items:[{...event,current:false}],truncated:false}};
 assert.equal(requireStoreSubscriptionHistory({...page,items:[historical]},20).items[0].observation_history?.items[0].current,false);
});
