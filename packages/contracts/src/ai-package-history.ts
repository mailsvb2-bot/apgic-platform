import type {AIPackageHistory} from "./generated/apgic-v1";
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const units=(value:unknown):value is number=>typeof value==="number"&&Number.isSafeInteger(value)&&value>=0&&value<=10000;
const time=(value:unknown):value is string=>typeof value==="string"&&Number.isFinite(Date.parse(value));
export function requireAIPackageHistory(raw:unknown,limit:number):AIPackageHistory{
  const invalid=()=>new Error("AI_PACKAGE_HISTORY_INVALID");
  if(!raw||typeof raw!=="object")throw invalid();
  const data=raw as Partial<AIPackageHistory>;
  if(data.scope!=="VERIFIED_AI_SESSION_PACKAGES"||!time(data.observed_at)||!Array.isArray(data.items)||data.items.length>limit)throw invalid();
  const ids=new Set<string>();
  for(const item of data.items){
    if(!item||!uuid.test(item.entitlement_id)||ids.has(item.entitlement_id)||!uuid.test(item.product_id)
      ||!time(item.captured_at)||!time(item.valid_until)||Date.parse(item.valid_until)<=Date.parse(item.captured_at)
      ||!["ACTIVE","EXPIRED","REVOKED","RESTRICTED","UNVERIFIED"].includes(item.state)
      ||!units(item.purchased_units)||item.purchased_units===0||!units(item.consumed_units)||!units(item.reserved_units)||!units(item.available_units)
      ||item.consumed_units+item.reserved_units>item.purchased_units
      ||item.available_units!==(item.state==="ACTIVE"?item.purchased_units-item.consumed_units-item.reserved_units:0))throw invalid();
    ids.add(item.entitlement_id);
  }
  if(data.next_cursor!==undefined&&(!uuid.test(data.next_cursor)||data.items.length!==limit||data.next_cursor!==data.items.at(-1)?.entitlement_id))throw invalid();
  return data as AIPackageHistory;
}
