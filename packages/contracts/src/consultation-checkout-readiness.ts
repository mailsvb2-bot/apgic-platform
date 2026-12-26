import type {ConsultationCheckoutReadiness,ConsultationCheckoutReadinessItem} from "./generated/apgic-v1";
import {formatFinanceMinor} from "./finance-money.ts";
const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export const consultationCheckoutReadinessPageSize=20;
export function consultationCheckoutReadinessPath(after="",admin=false){
 const query=new URLSearchParams({limit:String(consultationCheckoutReadinessPageSize)});
 if(after){if(!uuid.test(after))throw new Error("CONSULTATION_READINESS_INVALID");query.set("after",after)}
 return (admin?"/v1/admin/consultation-checkout-readiness":"/v1/specialist/offers/readiness")+"?"+query;
}
const fields=["offer_id","product_id","topic_id","price_minor","currency","publication_state","binding_state","route_state","configuration_state","checkout_enabled","webhook_enabled","checkout_state","payout_state"];
export function requireConsultationCheckoutReadiness(raw:unknown,expected:string,limit=consultationCheckoutReadinessPageSize):ConsultationCheckoutReadiness{
 const invalid=()=>new Error("CONSULTATION_READINESS_INVALID");
 if(!raw||typeof raw!=="object")throw invalid();
 const page=raw as Partial<ConsultationCheckoutReadiness>;
 if(Object.keys(page).some(k=>!["identity_id","observed_at","items","next_cursor"].includes(k))||!uuid.test(page.identity_id??""))throw invalid();
 if(page.identity_id!==expected)throw new Error("CONSULTATION_READINESS_SESSION_CHANGED");
 if(typeof page.observed_at!=="string"||!Number.isFinite(Date.parse(page.observed_at))||!Array.isArray(page.items)||page.items.length>limit)throw invalid();
 const ids=new Set<string>();
 for(const i of page.items){
  if(!i||Object.keys(i).some(k=>!fields.includes(k))||!uuid.test(i.offer_id)||ids.has(i.offer_id)||!uuid.test(i.product_id)||typeof i.topic_id!=="string"||!i.topic_id
   ||!Number.isSafeInteger(i.price_minor)||i.price_minor<=0||i.currency!=="RUB"||!["ELIGIBLE","PAUSED","NOT_ELIGIBLE"].includes(i.publication_state)
   ||!["NOT_CHECKED","MISSING","REVOKED","APPROVED"].includes(i.binding_state)||!["NOT_CHECKED","ROUTE_UNAVAILABLE","HEALTH_MISSING","HEALTH_STALE","HEALTH_BLOCKED","READY"].includes(i.route_state)
   ||!["NOT_CHECKED","APPROVED_CONFIG_UNAVAILABLE","POLICY_MISMATCH","RECEIPT_INVALID","LOCAL_TRUST_UNAVAILABLE","VERIFIED_LOCAL"].includes(i.configuration_state)
   ||typeof i.checkout_enabled!=="boolean"||typeof i.webhook_enabled!=="boolean"||!["BLOCKED","CONFIGURATION_READY"].includes(i.checkout_state)||i.payout_state!=="NOT_CONFIRMED")throw invalid();
  const ready=i.publication_state==="ELIGIBLE"&&i.binding_state==="APPROVED"&&i.route_state==="READY"&&i.configuration_state==="VERIFIED_LOCAL"&&i.checkout_enabled&&i.webhook_enabled;
  if((i.checkout_state==="CONFIGURATION_READY")!==ready||(i.publication_state!=="ELIGIBLE"&&(i.binding_state!=="NOT_CHECKED"||i.route_state!=="NOT_CHECKED"||i.configuration_state!=="NOT_CHECKED"))
   ||(i.binding_state!=="APPROVED"&&(i.route_state!=="NOT_CHECKED"||i.configuration_state!=="NOT_CHECKED")))throw invalid();
  ids.add(i.offer_id);
 }
 if(page.next_cursor!==undefined&&(!uuid.test(page.next_cursor)||page.items.length!==limit||page.next_cursor!==page.items.at(-1)?.offer_id))throw invalid();
 return page as ConsultationCheckoutReadiness;
}
export function consultationCheckoutReadinessLines(i:ConsultationCheckoutReadinessItem):string[]{
 const publication={ELIGIBLE:"Публикация и квалификация действуют.",PAUSED:"Предложение остановлено.",NOT_ELIGIBLE:"Публикация, квалификация или права на продукт не действуют."};
 const binding={NOT_CHECKED:"Банковская привязка не проверялась: предложение недействует.",MISSING:"Банковская привязка продавца не утверждена. Нужна настройка администратором.",REVOKED:"Банковская привязка отозвана. Нужна новая проверка администратором.",APPROVED:"Банковская привязка продавца утверждена."};
 const route={NOT_CHECKED:"Маршрут не проверен.",ROUTE_UNAVAILABLE:"Платёжный маршрут не соответствует требуемым условиям.",HEALTH_MISSING:"Нет данных о состоянии платёжного провайдера.",HEALTH_STALE:"Данные о состоянии провайдера устарели.",HEALTH_BLOCKED:"Провайдер или политика маршрутизации блокирует новые попытки.",READY:"Последняя проверка платёжного маршрута допускает новые попытки."};
 const config={NOT_CHECKED:"Локальная конфигурация не проверена.",APPROVED_CONFIG_UNAVAILABLE:"Утверждённая конфигурация отсутствует или не соответствует утверждению.",POLICY_MISMATCH:"Юридические условия или комиссия не соответствуют предложению.",RECEIPT_INVALID:"Настройки чека не прошли проверку.",LOCAL_TRUST_UNAVAILABLE:"Локальные настройки защищённого соединения с банком недоступны.",VERIFIED_LOCAL:"Локальная конфигурация и параметры чека согласованы."};
 const topics:Record<string,string>={anxiety:"Тревога",sleep:"Сон",relationships:"Отношения",career:"Карьера"};
 return [formatFinanceMinor(i.price_minor,i.currency)+" · "+(topics[i.topic_id]??i.topic_id),publication[i.publication_state],binding[i.binding_state],route[i.route_state],config[i.configuration_state],
 ...(i.checkout_enabled?[]:["Запуск оплаты отключён."]),...(i.webhook_enabled?[]:["Приём подтверждений оплаты отключён."]),
 i.checkout_state==="CONFIGURATION_READY"?"Локальная готовность оплаты подтверждена; конкретный заказ, слот и банковский ответ проверяются отдельно.":"Оплата сейчас не готова. Устраните указанные ограничения; обращайтесь к администратору.",
 "Готовность банковских выплат этим экраном не подтверждается. История расчётов проверяется отдельно."];
}
