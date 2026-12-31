import type {ConsultationPackageConfiguration,ConsultationPackageTerms,ConsultationPackagePreparation,ConsultationPackageView} from "./generated/apgic-v1";
export const consultationPackageBlocked="BLOCKED_CAPTURE_ALLOCATION_UNVERIFIED";
export const consultationPackageMessage="Покупка и использование пакета недоступны: не подтверждены приём оплаты пакета, правила отмены и возврата, распределение цены между консультациями и учёт использования каждой консультации. Подготовка не создаёт заказ, оплату, резерв времени или право на консультацию.";
export const consultationPackagePath="/v1/client/personal/consultation-packages";
export type ConsultationPackagePage={offer?:string;preparation?:string};
export function consultationPackagePagePath(page:ConsultationPackagePage):string{
 const params=new URLSearchParams();if(page.offer){if(!isUUID(page.offer))throw invalid();params.set("offer_cursor",page.offer);}if(page.preparation){if(!isUUID(page.preparation))throw invalid();params.set("preparation_cursor",page.preparation);}const encoded=params.toString();return consultationPackagePath+(encoded?`?${encoded}`:"");
}
export function consultationPackageVisiblePreparations(v:ConsultationPackageView){return [...v.current_preparations,...v.preparations.filter(p=>!v.current_preparations.some(c=>c.id===p.id))];}
export function consultationPackageOfferPrepared(v:ConsultationPackageView,productID:string){return v.current_preparations.some(p=>p.terms.product_id===productID);}

const uuid=/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
const isUUID=(value:unknown):value is string=>typeof value==="string"&&uuid.test(value);
const int=(value:unknown,min:number,max:number):value is number=>typeof value==="number"&&Number.isSafeInteger(value)&&value>=min&&value<=max;
const time=(x:unknown)=>typeof x==="string"&&Number.isFinite(Date.parse(x));
const invalid=()=>new Error("CONSULTATION_PACKAGE_RESPONSE_INVALID");
const owner=(value:unknown,expected:string)=>{if(!isUUID(value))throw invalid();if(value!==expected)throw new Error("CONSULTATION_PACKAGE_SESSION_CHANGED");};
export function validConsultationPackagePlan(plan:unknown,units:number,total:number):plan is number[]{
 return Array.isArray(plan)&&plan.length===units&&plan.every(v=>int(v,1,10000000000))&&plan.reduce((sum,v)=>sum+v,0)===total;
}
export function consultationPackagePlanningLabel(t:ConsultationPackageTerms):string{
 return t.planned_unit_amounts_minor
  ? "План распределения цены сохранён; это не подтверждение оплаты, возврата, списания консультаций или расчёта со специалистом."
  : "План распределения цены по консультациям не задан.";
}
export function requireConsultationPackageTerms(value:unknown):ConsultationPackageTerms{
 const t=value as ConsultationPackageTerms;
 if(!t||!isUUID(t.id)||!isUUID(t.product_id)||!isUUID(t.specialist_offer_id)||typeof t.product_name!=="string"||!t.product_name||typeof t.service_name!=="string"||!t.service_name||!int(t.revision,1,Number.MAX_SAFE_INTEGER)||!int(t.session_units,1,1000)||!int(t.validity_days,1,365)||!int(t.amount_minor,1,10000000000)||t.currency!=="RUB"||!time(t.created_at)||typeof t.eligible!=="boolean")throw invalid();
 if(t.planned_unit_amounts_minor!==undefined&&!validConsultationPackagePlan(t.planned_unit_amounts_minor,t.session_units,t.amount_minor))throw invalid();
 return t;
}
export function requireConsultationPackagePreparation(value:unknown,expectedIdentity:string):ConsultationPackagePreparation{
 const p=value as ConsultationPackagePreparation;
 if(!p)throw invalid();owner(p.identity_id,expectedIdentity);
 if(!isUUID(p.id)||!time(p.expires_at)||p.checkout_state!==consultationPackageBlocked||p.order_created!==false||p.service_access!==false||!["PREPARED","CANCELLED","EXPIRED","STALE_TERMS","BLOCKED"].includes(p.state))throw invalid();
 requireConsultationPackageTerms(p.terms);return p;
}
export function requireConsultationPackageView(value:unknown,expectedIdentity:string):ConsultationPackageView{
 const v=value as ConsultationPackageView;if(!v)throw invalid();owner(v.identity_id,expectedIdentity);
 if(v.checkout_state!==consultationPackageBlocked||!Array.isArray(v.offers)||v.offers.length>50||!Array.isArray(v.preparations)||v.preparations.length>50||!Array.isArray(v.current_preparations)||v.current_preparations.length>50)throw invalid();
 for(const row of v.offers){requireConsultationPackageTerms(row);if(!row.eligible)throw invalid();}
 for(const row of v.preparations)requireConsultationPackagePreparation(row,expectedIdentity);
 const active=v.preparations.filter(x=>["PREPARED","STALE_TERMS","BLOCKED"].includes(x.state));
 for(const row of v.current_preparations){requireConsultationPackagePreparation(row,expectedIdentity);if(!["PREPARED","STALE_TERMS","BLOCKED"].includes(row.state)||!v.offers.some(o=>o.product_id===row.terms.product_id))throw invalid();const history=v.preparations.find(p=>p.id===row.id);if(history&&(history.state!==row.state||history.terms.id!==row.terms.id))throw invalid();}
 if(new Set(v.current_preparations.map(p=>p.id)).size!==v.current_preparations.length||new Set(v.current_preparations.map(p=>p.terms.product_id)).size!==v.current_preparations.length||active.some(p=>v.offers.some(o=>o.product_id===p.terms.product_id)&&!v.current_preparations.some(c=>c.id===p.id)))throw invalid();
 if(v.next_offer_cursor!==undefined&&(!isUUID(v.next_offer_cursor)||v.offers.length!==50||v.offers[v.offers.length-1]?.id!==v.next_offer_cursor)||v.next_preparation_cursor!==undefined&&(!isUUID(v.next_preparation_cursor)||v.preparations.length!==50||v.preparations[v.preparations.length-1]?.id!==v.next_preparation_cursor))throw invalid();
 if(new Set(v.offers.map(x=>x.product_id)).size!==v.offers.length||new Set(v.preparations.map(x=>x.id)).size!==v.preparations.length||new Set(active.map(x=>x.terms.product_id)).size!==active.length)throw invalid();return v;
}
const offersRevision=(v:unknown):v is string=>typeof v==="string"&&/^[a-f0-9]{64}$/.test(v);
function validPackageOffer(o:ConsultationPackageConfiguration["eligible_offers"][number]){return !!o&&isUUID(o.id)&&typeof o.service_name==="string"&&!!o.service_name&&typeof o.topic_id==="string"&&!!o.topic_id;}
export function consultationPackageConfigurationPath(path:string,cursor?:string,revision?:string):string{
 if(cursor===undefined&&revision===undefined)return path;
 if(!isUUID(cursor)||!offersRevision(revision))throw invalid();
 return path+"?"+new URLSearchParams({offer_cursor:cursor,offers_revision:revision});
}
export function consultationPackageConfigurationOptions(v:ConsultationPackageConfiguration){
 return v.configured_offer&&!v.eligible_offers.some(o=>o.id===v.configured_offer?.id)?[v.configured_offer,...v.eligible_offers]:v.eligible_offers;
}
export function requireConsultationPackageConfiguration(value:unknown,expectedProduct:string,expectedIdentity?:string,expectedRevision?:string):ConsultationPackageConfiguration{
 const v=value as ConsultationPackageConfiguration;if(!v||!isUUID(v.identity_id)||v.product_id!==expectedProduct||v.checkout_state!==consultationPackageBlocked||!Array.isArray(v.eligible_offers)||v.eligible_offers.length>50)throw invalid();
 if(expectedIdentity)owner(v.identity_id,expectedIdentity);
 if(v.eligible_offers.some(o=>!validPackageOffer(o))||new Set(v.eligible_offers.map(o=>o.id)).size!==v.eligible_offers.length)throw invalid();
 if(v.terms!==undefined){const t=requireConsultationPackageTerms(v.terms);if(t.product_id!==expectedProduct)throw invalid();}
 if(v.offers_revision!==undefined&&!offersRevision(v.offers_revision)||expectedRevision!==undefined&&v.offers_revision!==expectedRevision)throw invalid();
 if(v.next_offer_cursor!==undefined&&(!offersRevision(v.offers_revision)||!isUUID(v.next_offer_cursor)||v.eligible_offers.length!==50||v.eligible_offers[49]?.id!==v.next_offer_cursor))throw invalid();
 if(v.configured_offer!==undefined){
  const o=v.configured_offer, duplicate=v.eligible_offers.find(x=>x.id===o.id);
  if(!offersRevision(v.offers_revision)||!validPackageOffer(o)||!v.terms?.eligible||v.terms.specialist_offer_id!==o.id||v.terms.service_name!==o.service_name||duplicate&&(duplicate.service_name!==o.service_name||duplicate.topic_id!==o.topic_id))throw invalid();
 }else if(v.offers_revision!==undefined&&v.terms?.eligible)throw invalid();
 return v;
}
export function consultationPackageReadback(status:number,value:unknown,identity:string):ConsultationPackageView{
 if(status===401||status===403)throw new Error("CONSULTATION_PACKAGE_SESSION_CHANGED");
 if(status!==200)throw new Error("CONSULTATION_PACKAGE_UNAVAILABLE");
 return requireConsultationPackageView(value,identity);
}
export function consultationPackagePresentation(t:ConsultationPackageTerms):string{
 return `${t.session_units} консультаций · ${(t.amount_minor/100).toLocaleString("ru-RU")} ₽ · срок ${t.validity_days} дн. после подтверждённой оплаты (пока недоступна)`;
}
export const consultationPackagePreparationLabel:Record<ConsultationPackagePreparation["state"],string>={PREPARED:"Подготовлено без оплаты",CANCELLED:"Отменено",EXPIRED:"Срок подготовки истёк",STALE_TERMS:"Условия изменились; исходная цена сохранена",BLOCKED:"Предложение недоступно"};
export function consultationPackageIdempotencyKey(termsID:string):string{
 if(!isUUID(termsID))throw invalid();return `package-${termsID}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;
}
