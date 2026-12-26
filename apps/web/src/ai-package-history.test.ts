import {test} from "node:test";
import {strict as assert} from "node:assert";
import {requireAIPackageHistory} from "../../../packages/contracts/src/ai-package-history.ts";
const item={entitlement_id:"00000000-0000-4000-8000-000000000001",product_id:"00000000-0000-4000-8000-000000000002",order_id:"00000000-0000-4000-8000-000000000003", amount_minor:10000,currency:"RUB",store_method:"APPLE_IAP",verified_at:"2026-12-25T10:00:01Z",captured_at:"2026-12-25T10:00:00Z",valid_until:"2026-12-26T10:00:00Z",state:"ACTIVE",purchased_units:3,reserved_units:1,consumed_units:1,available_units:1};
const page={scope:"VERIFIED_AI_SESSION_PACKAGES",identity_id:item.entitlement_id,checkout_state:"STORE_CHECKOUT_UNAVAILABLE",observed_at:"2026-12-25T13:00:00Z",items:[item]};
test("package service units match immutable purchased allowance",()=>assert.equal(requireAIPackageHistory(page,20).items[0].available_units,1));
test("rejects excess consumption, guessed term and expired availability",()=>{
 for(const bad of [{...item,consumed_units:4},{...item,state:"EXPIRED"},{...item,valid_until:item.captured_at},{...item,valid_until:page.observed_at},{...item,available_units:2},{...item,amount_minor:0},{...item,currency:"rub"},{...item,store_method:"BANK_CARD"},{...item,verified_at:"2026-12-26T00:00:00Z"}]){
  assert.throws(()=>requireAIPackageHistory({...page,items:[bad]},20));
 }
});
