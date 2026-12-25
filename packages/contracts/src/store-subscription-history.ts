import type {StoreSubscriptionHistory} from "./generated/apgic-v1";
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const timestamp=(value:unknown):value is string=>typeof value==="string"&&Number.isFinite(Date.parse(value));
const states=["INITIAL_PURCHASE","ACTIVE","GRACE","HOLD","EXPIRED","REVOKED","REVIEW_REQUIRED","UNVERIFIED"];
const managementTargets=["https://apps.apple.com/account/subscriptions","https://play.google.com/store/account/subscriptions"];
const allowedStates=["INITIAL_PURCHASE","ACTIVE","GRACE"];
export function requireStoreSubscriptionHistory(raw:unknown,limit:number):StoreSubscriptionHistory{
 const invalid=()=>new Error("SUBSCRIPTION_HISTORY_INVALID");
 if(!raw||typeof raw!=="object")throw invalid();
 const data=raw as Partial<StoreSubscriptionHistory>;
 if(data.scope!=="EXTERNAL_STORE_SUBSCRIPTIONS"||!timestamp(data.observed_at)||!Array.isArray(data.items)||data.items.length>limit)throw invalid();
 const ids=new Set<string>();
 for(const item of data.items){
  if(!item||typeof item.entitlement_id!=="string"||!uuid.test(item.entitlement_id)||ids.has(item.entitlement_id)
    ||typeof item.product_ref!=="string"||!item.product_ref||!states.includes(item.access_state)
    ||item.access_allowed!==allowedStates.includes(item.access_state)
    ||!timestamp(item.purchase_recorded_at)||(item.provider_observed_at!==undefined&&!timestamp(item.provider_observed_at))
    ||item.period_end_known!==false||!item.management||item.management.entitlement_id!==item.entitlement_id
    ||item.management.billing_cancelled_by_apgic!==false)throw invalid();
  ids.add(item.entitlement_id);
  const management=item.management;
  if(management.action==="MANAGE_EXTERNALLY"){
   if(!managementTargets.includes(management.management_target)||["UNVERIFIED","REVIEW_REQUIRED"].includes(item.access_state))throw invalid();
  }else if(management.action!=="CONFIG_REQUIRED"||management.management_target!=="")throw invalid();
 }
 if(data.next_cursor!==undefined&&(!uuid.test(data.next_cursor)||data.items.length!==limit||data.next_cursor!==data.items.at(-1)?.entitlement_id))throw invalid();
 return data as StoreSubscriptionHistory;
}
