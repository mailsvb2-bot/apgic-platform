import type {StoreSubscriptionObservationPage} from "./generated/apgic-v1";
const uuid=/^[0-9a-f]{8}(?:-[0-9a-f]{4}){3}-[0-9a-f]{12}$/i;
const isID=(v:unknown):v is string=>typeof v==="string"&&uuid.test(v);
const date=(v:unknown):v is string=>typeof v==="string"&&Number.isFinite(Date.parse(v));
export const storeObservationLimit=10;
export function storeObservationPath(id:string,after=""){
 if(!isID(id)||(after&&!isID(after)))throw Error("SUBSCRIPTION_HISTORY_INVALID");
 const q=new URLSearchParams({limit:String(storeObservationLimit)});if(after)q.set("after",after);
 return "/v1/finance/subscriptions/"+id+"/observations?"+q;
}
export function requireStoreObservationPage(raw:unknown,owner:string,id:string,after=""):StoreSubscriptionObservationPage{
 if(!raw||typeof raw!=="object")throw Error("SUBSCRIPTION_HISTORY_INVALID");
 const p=raw as StoreSubscriptionObservationPage;
 if(p.identity_id!==owner)throw Error("SUBSCRIPTION_SESSION_CHANGED");
 if(p.entitlement_id!==id||!isID(p.entitlement_id)||!isID(p.identity_id)||!date(p.observed_at)||!["INITIAL_PURCHASE","ACTIVE","GRACE","HOLD","EXPIRED","REVOKED"].includes(p.access_state)||!Array.isArray(p.items)||p.items.length>storeObservationLimit)throw Error("SUBSCRIPTION_HISTORY_INVALID");
 const seen=new Set<string>();
 for(const [index,row] of p.items.entries()){
  if(!row||!isID(row.event_id)||row.event_id===after||seen.has(row.event_id)||!date(row.occurred_at)||!["GRACE","HOLD","EXPIRED","REVOKED"].includes(row.state_after)||typeof row.current!=="boolean"||(row.current&&(after!==""||index!==0||row.state_after!==p.access_state)))throw Error("SUBSCRIPTION_HISTORY_INVALID");
  seen.add(row.event_id);
 }
 if(p.next_cursor!==undefined&&(!isID(p.next_cursor)||p.items.length!==storeObservationLimit||p.next_cursor!==p.items.at(-1)?.event_id))throw Error("SUBSCRIPTION_HISTORY_INVALID");
 return p;
}
