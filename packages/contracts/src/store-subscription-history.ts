import type {StoreSubscriptionHistory} from "./generated/apgic-v1";
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
const timestamp=(value:unknown):value is string=>typeof value==="string"&&Number.isFinite(Date.parse(value));
const states=["INITIAL_PURCHASE","ACTIVE","GRACE","HOLD","EXPIRED","REVOKED","REVIEW_REQUIRED","UNVERIFIED"];
const managementTargets=["https://apps.apple.com/account/subscriptions","https://play.google.com/store/account/subscriptions"];
const allowedStates=["INITIAL_PURCHASE","ACTIVE","GRACE"];
export function requireStoreSubscriptionHistory(raw:unknown,limit:number,expectedIdentity?:string):StoreSubscriptionHistory{
 const invalid=()=>new Error("SUBSCRIPTION_HISTORY_INVALID");
 if(!raw||typeof raw!=="object")throw invalid();
 const data=raw as Partial<StoreSubscriptionHistory>;
 if(typeof data.identity_id!=="string"||!uuid.test(data.identity_id))throw invalid();
 if(expectedIdentity!==undefined&&data.identity_id!==expectedIdentity)throw new Error("SUBSCRIPTION_SESSION_CHANGED");
 if(data.scope!=="EXTERNAL_STORE_SUBSCRIPTIONS"||!timestamp(data.observed_at)||!Array.isArray(data.items)||data.items.length>limit)throw invalid();
 const ids=new Set<string>();
 for(const item of data.items){
  if(!item||typeof item.entitlement_id!=="string"||!uuid.test(item.entitlement_id)||ids.has(item.entitlement_id)
    ||typeof item.product_ref!=="string"||!item.product_ref||!states.includes(item.access_state)
    ||item.access_allowed!==allowedStates.includes(item.access_state)
    ||!timestamp(item.purchase_recorded_at)||(item.provider_observed_at!==undefined&&!timestamp(item.provider_observed_at))
    ||item.period_end_known!==false||!item.management||item.management.entitlement_id!==item.entitlement_id
    ||item.management.billing_cancelled_by_apgic!==false)throw invalid();
  const notice=item.lifecycle_notice;
  if(notice!==undefined){
   const expected:Record<string,string>={GRACE:"STORE_SUBSCRIPTION_GRACE",HOLD:"STORE_SUBSCRIPTION_HOLD",EXPIRED:"STORE_SUBSCRIPTION_EXPIRED",REVOKED:"STORE_SUBSCRIPTION_REVOKED"};
   if(!notice||notice.state!=="TRANSPORT_NOT_CONFIGURED"||notice.purpose!==expected[item.access_state]||!timestamp(notice.created_at)||!item.provider_observed_at)throw invalid();
  }
  const history=item.observation_history;
  if(history!==undefined){
   if(!history||["UNVERIFIED","REVIEW_REQUIRED"].includes(item.access_state)||typeof history.truncated!=="boolean"||
      !Array.isArray(history.items)||history.items.length>10||(history.truncated&&history.items.length!==10))throw invalid();
   const eventIDs=new Set<string>();
   for(const [index,event] of history.items.entries()){
    if(!event||typeof event.event_id!=="string"||!uuid.test(event.event_id)||eventIDs.has(event.event_id)||
       !timestamp(event.occurred_at)||!["GRACE","HOLD","EXPIRED","REVOKED"].includes(event.state_after)||
       typeof event.current!=="boolean"||(event.current&&(index!==0||event.state_after!==item.access_state||!item.lifecycle_notice)))throw invalid();
    eventIDs.add(event.event_id);
   }
   if(item.lifecycle_notice&&!history.items[0]?.current)throw invalid();
  }
  ids.add(item.entitlement_id);
  const management=item.management;
  if(management.action==="MANAGE_EXTERNALLY"){
   if(!managementTargets.includes(management.management_target)||["UNVERIFIED","REVIEW_REQUIRED"].includes(item.access_state))throw invalid();
  }else if(management.action!=="CONFIG_REQUIRED"||management.management_target!=="")throw invalid();
 }
 if(data.next_cursor!==undefined&&(!uuid.test(data.next_cursor)||data.items.length!==limit||data.next_cursor!==data.items.at(-1)?.entitlement_id))throw invalid();
 return data as StoreSubscriptionHistory;
}

// An action must use the exact, freshly reread owner row and original store.
// No caller-provided arbitrary target can be substituted after state changes.
export function requireSubscriptionManagementTarget(page:StoreSubscriptionHistory,entitlement:string,target:string):string{
 const item=page.items.find(candidate=>candidate.entitlement_id===entitlement);
 if(!item||item.management.action!=="MANAGE_EXTERNALLY"||item.management.management_target!==target||!managementTargets.includes(target))
  throw new Error("ENTITLEMENT_MANAGEMENT_CHANGED");
 return target;
}

// One read-only owner contract for web and native. Identity mismatch is not
// a transport error and must invalidate the parent cabinet. A failed request
// or malformed same-owner page clears only this independent projection.
export type SubscriptionHistoryResponse={status:number;ok:boolean;value:unknown};
export const subscriptionHistoryLimit=20;
export const subscriptionHistoryRefreshMS=5000;
export function subscriptionHistoryPath(after=""):string{
 const query=new URLSearchParams({limit:String(subscriptionHistoryLimit)});
 if(after){if(!uuid.test(after))throw new Error("SUBSCRIPTION_HISTORY_INVALID");query.set("after",after);}
 return "/v1/finance/subscriptions?"+query;
}
export function subscriptionHistoryPage(response:SubscriptionHistoryResponse,expectedIdentity:string):StoreSubscriptionHistory{
 if(response.status===401||response.status===403)throw new Error("SUBSCRIPTION_SESSION_CHANGED");
 if(response.status===404)throw new Error("SUBSCRIPTION_CURSOR_NOT_FOUND");
 if(!response.ok)throw new Error("SUBSCRIPTION_HISTORY_UNAVAILABLE");
 return requireStoreSubscriptionHistory(response.value,subscriptionHistoryLimit,expectedIdentity);
}
export function subscriptionHistoryError(error:unknown):string{
 const code=error instanceof Error?error.message:"";
 return code==="SUBSCRIPTION_CURSOR_NOT_FOUND"?"Страница недоступна. Обновите список.":code==="SUBSCRIPTION_HISTORY_INVALID"?"Сервер вернул непроверенные сведения.":"Не удалось получить подтверждённые подписки.";
}
export const subscriptionStateLabels:Record<string,string>={INITIAL_PURCHASE:"Подтверждена первоначальная покупка",ACTIVE:"Действующая по последнему событию",GRACE:"Льготный период по последнему событию",HOLD:"Доступ приостановлен по событию магазина",EXPIRED:"Подписка истекла",REVOKED:"Право отозвано",REVIEW_REQUIRED:"Требуется сверка",UNVERIFIED:"Право не подтверждено"};
export const subscriptionPurchaseLabel=(state:string)=>["UNVERIFIED","REVIEW_REQUIRED"].includes(state)?"Запись о покупке":"Покупка подтверждена";

export function subscriptionNoticeLabel(item:StoreSubscriptionHistory["items"][number]):string|undefined{
 return item.lifecycle_notice?"Изменение подписки зафиксировано в APGIC. Внешнее уведомление не отправлено: доставка ещё не настроена.":undefined;
}

// Recovery advice is derived from the current canonical access status; the
// historical observations themselves never authorize or confirm a renewal.
export function subscriptionRecoveryLabel(item:StoreSubscriptionHistory["items"][number]):string|undefined{
 if(item.management.action!=="MANAGE_EXTERNALLY")return undefined;
 switch(item.access_state){
  case "GRACE":return "Доступ пока действует. Проверьте способ оплаты в исходном магазине, затем обновите этот список.";
  case "HOLD":return "Доступ приостановлен. Проверьте оплату в исходном магазине и обновите список. Если магазин подтвердил оплату, а доступ не восстановился, обратитесь в поддержку. Автоматическое подтверждение продления пока не подключено.";
  case "EXPIRED":return "Доступ истёк. Если магазин подтвердил продление, обновите список; если доступ не восстановился, обратитесь в поддержку. Автоматическое подтверждение продления пока не подключено.";
  case "REVOKED":return "Доступ отозван. Уточните состояние подписки в исходном магазине. APGIC не подтверждает возврат или новое списание.";
  default:return undefined;
 }
}
export function subscriptionObservationLabel(event:NonNullable<StoreSubscriptionHistory["items"][number]["observation_history"]>["items"][number]):string{
 return new Date(event.occurred_at).toLocaleString("ru-RU")+" — "+subscriptionStateLabels[event.state_after]+(event.current?" (текущее подтверждённое наблюдение)":" (историческое наблюдение)");
}
