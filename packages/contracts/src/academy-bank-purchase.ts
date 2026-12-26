// Canonical read-only interpretation of the existing Academy Commerce owner.
// A redirect, browser return or local cache is never payment or access proof.
export type AcademyBankNotice={id:string;purpose:"ACADEMY_ORDER_CREATED"|"ACADEMY_PAYMENT_CONFIRMED"|"ACADEMY_ACCESS_GRANTED"|"ACADEMY_REFUND_CONFIRMED";created_at:string;delivery_state:"TRANSPORT_NOT_CONFIGURED"};
export const academyBankNoticeLabels:Record<AcademyBankNotice["purpose"],string>={ACADEMY_ORDER_CREATED:"Заказ создан",ACADEMY_PAYMENT_CONFIRMED:"Оплата подтверждена",ACADEMY_ACCESS_GRANTED:"Доступ к курсу предоставлен",ACADEMY_REFUND_CONFIRMED:"Возврат подтверждён"};
export const academyBankNoticeDeliveryLabel="Запись в кабинете. Внешняя доставка не подключена.";
export type BankStatus={order_id:string;course_id:string;course_title:string;ordered_at:string;amount_minor:number;currency:"RUB";payment_state:string;provider_reference_recorded:boolean;entitlement_active:boolean;entitlement_id?:string;refund_state?:string;refund_id?:string;refund_verified?:boolean;fiscal_receipt_state?:"NOT_VERIFIED";requires_reconciliation:boolean;next_action:string;notices?:AcademyBankNotice[]};
export type BankHistory={identity_id:string;orders:BankStatus[];next_cursor?:string};
export type BankRedirect={order_id:string;payment_url:string;state:string};
export const bankUUID=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export function bankPaymentURL(raw:string):string{
 const url=new URL(raw);
 if(url.protocol!=="https:"||url.username||url.password||url.port||url.hash||!/(^|\.)(tbank|tinkoff)\.ru$/i.test(url.hostname))throw new Error("Некорректная банковская ссылка.");
 return url.href;
}
const states=new Set(["CREATED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"]);
const refunds=new Set(["REQUESTED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"]);
function nextAction(row:BankStatus):string{
 if(row.refund_state==="SUCCEEDED")return row.refund_verified===true?"REFUNDED":"RECONCILE";
 if(["REQUESTED","SENT","PENDING","AMBIGUOUS"].includes(row.refund_state??""))return "WAIT_REFUND";
 if(row.payment_state==="SUCCEEDED"&&row.entitlement_active)return "OPEN_COURSE";
 if(row.requires_reconciliation)return "RECONCILE";
 if(row.payment_state==="CREATED"&&!row.provider_reference_recorded)return "CONTINUE_CHECKOUT";
 if(row.payment_state==="SUCCEEDED")return "WAIT_ACCESS";
 if(row.payment_state==="FAILED_TERMINAL")return "PAYMENT_FAILED";
 return "CHECK_STATUS";
}
export function requireBankStatus(value:unknown,expectedCourse?:string,expectedOrder?:string):BankStatus{
 const row=value as BankStatus;
 if(!row||typeof row.order_id!=="string"||!bankUUID.test(row.order_id)||typeof row.course_id!=="string"||!bankUUID.test(row.course_id)||
 (expectedCourse&&row.course_id!==expectedCourse)||(expectedOrder&&row.order_id!==expectedOrder)||
 typeof row.course_title!=="string"||typeof row.ordered_at!=="string"||!Number.isFinite(Date.parse(row.ordered_at))||
 !Number.isSafeInteger(row.amount_minor)||row.amount_minor<=0||row.currency!=="RUB"||!states.has(row.payment_state)||
 typeof row.provider_reference_recorded!=="boolean"||typeof row.entitlement_active!=="boolean"||
 typeof row.requires_reconciliation!=="boolean"||(row.entitlement_id!==undefined&&!bankUUID.test(row.entitlement_id))||
 (row.refund_state!==undefined&&(!refunds.has(row.refund_state)||typeof row.refund_id!=="string"||!bankUUID.test(row.refund_id)))||
 (row.entitlement_active&&(row.payment_state!=="SUCCEEDED"||!row.entitlement_id||row.refund_state==="SUCCEEDED"))||
 (row.refund_verified!==undefined&&typeof row.refund_verified!=="boolean")||(row.refund_verified===true&&row.refund_state!=="SUCCEEDED")||
 (row.fiscal_receipt_state!==undefined&&row.fiscal_receipt_state!=="NOT_VERIFIED")||
 row.next_action!==nextAction(row))throw new Error("Заказ не подтверждён сервером.");
 let notices:AcademyBankNotice[]|undefined;
 if(row.notices!==undefined){
  if(!Array.isArray(row.notices)||row.notices.length>4)throw new Error("История уведомлений не подтверждена.");
  notices=row.notices.map(value=>{
   if(!value||typeof value!=="object"||Object.keys(value).length!==4||typeof value.id!=="string"||!bankUUID.test(value.id)||
    typeof value.purpose!=="string"||!Object.hasOwn(academyBankNoticeLabels,value.purpose)||
    typeof value.created_at!=="string"||!Number.isFinite(Date.parse(value.created_at))||value.delivery_state!=="TRANSPORT_NOT_CONFIGURED")throw new Error("История уведомлений не подтверждена.");
   return {id:value.id,purpose:value.purpose,created_at:value.created_at,delivery_state:value.delivery_state};
  });
  if(new Set(notices.map(n=>n.id)).size!==notices.length||new Set(notices.map(n=>n.purpose)).size!==notices.length)throw new Error("История уведомлений неоднозначна.");
 }
 return {...row,refund_verified:row.refund_verified===true,fiscal_receipt_state:"NOT_VERIFIED",...(notices?{notices}:{})};
}
export function requireBankHistory(value:unknown):BankHistory{
 const data=value as BankHistory;
 if(!data||typeof data.identity_id!=="string"||!bankUUID.test(data.identity_id)||!Array.isArray(data.orders)||data.orders.length>50||
 (data.next_cursor!==undefined&&(!bankUUID.test(data.next_cursor)||data.orders.at(-1)?.order_id!==data.next_cursor)))throw new Error("История покупок не подтверждена сервером.");
 const orders=data.orders.map(row=>requireBankStatus(row));
 if(new Set(orders.map(row=>row.order_id)).size!==orders.length||new Set(orders.map(row=>row.course_id)).size!==orders.length)throw new Error("История покупок неоднозначна.");
 return {...data,orders};
}
export function bankOrderLabel(row:BankStatus){
 switch(row.next_action){
 case "OPEN_COURSE":return "Покупка подтверждена сервером. Откройте обучение.";
 case "REFUNDED":return "Возврат подтверждён. Повторная оплата недоступна.";
 case "WAIT_REFUND":return "Ожидается подтверждение возврата.";
 case "CONTINUE_CHECKOUT":return "Заказ создан. Можно продолжить оплату.";
 case "WAIT_ACCESS":return "Оплата подтверждена; доступ ещё не подтверждён.";
 case "PAYMENT_FAILED":return "Оплата завершилась без подтверждения. Новая оплата не создаётся автоматически.";
 case "RECONCILE":return "Банк проверяет операцию. Не оформляйте повторную покупку.";
 default:return "Оплата не подтверждена. Проверяем состояние автоматически.";
 }
}

// Older clients may omit the field. Missing evidence is still unknown, never
// a fiscal receipt. A PSP webhook digest or payment confirmation is not one.
export function bankFiscalReceiptLabel(row:BankStatus):string|null{
 return row.payment_state==="SUCCEEDED"?"Фискальный чек не подтверждён в APGIC. Подтверждение оплаты не заменяет фискальный чек.":null;
}
