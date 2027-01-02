// Canonical read-only interpretation of the existing Academy Commerce owner.
// A redirect, browser return or local cache is never payment or access proof.
export type AcademyBankNotice={id:string;purpose:"ACADEMY_ORDER_CREATED"|"ACADEMY_PAYMENT_CONFIRMED"|"ACADEMY_ACCESS_GRANTED"|"ACADEMY_REFUND_CONFIRMED";created_at:string;delivery_state:"TRANSPORT_NOT_CONFIGURED"};
export const academyBankNoticeLabels:Record<AcademyBankNotice["purpose"],string>={ACADEMY_ORDER_CREATED:"Заказ создан",ACADEMY_PAYMENT_CONFIRMED:"Оплата подтверждена",ACADEMY_ACCESS_GRANTED:"Доступ к курсу предоставлен",ACADEMY_REFUND_CONFIRMED:"Возврат подтверждён"};
export const academyBankNoticeDeliveryLabel="Запись в кабинете. Внешняя доставка не подключена.";
export type AccessRecoveryState="PAYMENT_NOT_VERIFIED"|"REVIEW_REQUIRED"|"REFUND_PENDING"|"REFUNDED"|"ACCESS_ACTIVE"|"ACCESS_REVOKED"|"ACCESS_EXPIRED"|"RESTORE_ELIGIBLE";
export type BankStatus={attempt_id?:string;payment_verified?:boolean;capture_confirmed_at?:string;access_recovery_state?:AccessRecoveryState;order_id:string;course_id:string;course_title:string;ordered_at:string;amount_minor:number;currency:"RUB";payment_state:string;provider_reference_recorded:boolean;entitlement_active:boolean;entitlement_id?:string;refund_state?:string;refund_id?:string;refund_verified?:boolean;fiscal_receipt_state?:"NOT_VERIFIED";requires_reconciliation:boolean;next_action:string;notices?:AcademyBankNotice[]};
export type BankHistory={identity_id:string;orders:BankStatus[];next_cursor?:string};
export type BankRedirect={order_id:string;payment_url:string;state:string};
export const bankUUID=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;
export function bankPaymentURL(raw:string):string{
 const url=new URL(raw);
 if(url.protocol!=="https:"||url.username||url.password||url.port||url.hash||!/(^|\.)(tbank|tinkoff)\.ru$/i.test(url.hostname))throw new Error("Некорректная банковская ссылка.");
 return url.href;
}
const states=new Set(["CREATED","SENT","PENDING","SUCCEEDED","FAILED_TERMINAL","AMBIGUOUS"]);
const recoveryLabels:Record<AccessRecoveryState,string>={PAYMENT_NOT_VERIFIED:"Подтверждённое списание пока отсутствует.",REVIEW_REQUIRED:"Для доступа требуется проверка исходных доказательств. Не оформляйте повторную покупку.",REFUND_PENDING:"Восстановление доступа остановлено до проверки возврата.",REFUNDED:"Возврат подтверждён; повторное восстановление доступа недоступно.",ACCESS_ACTIVE:"Доступ к курсу подтверждён.",ACCESS_REVOKED:"Доступ к курсу отозван. Автоматическое восстановление недоступно.",ACCESS_EXPIRED:"Срок доступа истёк. Автоматическое восстановление недоступно.",RESTORE_ELIGIBLE:"Доступ ожидает автоматического восстановления по исходной подтверждённой покупке. Повторно платить не нужно."};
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
 // Legacy responses omit all four fields; never invent stronger recovery or capture evidence.
 const recoveryPresent=row.attempt_id!==undefined||row.payment_verified!==undefined||row.capture_confirmed_at!==undefined||row.access_recovery_state!==undefined;
 if(recoveryPresent){
  const recovery=row.access_recovery_state;
  if(!row.attempt_id||!bankUUID.test(row.attempt_id)||typeof row.payment_verified!=="boolean"||!recovery||!Object.hasOwn(recoveryLabels,recovery)||
   (row.payment_verified?(row.payment_state!=="SUCCEEDED"||typeof row.capture_confirmed_at!=="string"||!Number.isFinite(Date.parse(row.capture_confirmed_at))):row.capture_confirmed_at!==undefined)||
   (row.entitlement_active&&!row.payment_verified)||
   (recovery==="RESTORE_ELIGIBLE"&&(!row.payment_verified||row.entitlement_active||row.entitlement_id!==undefined||row.refund_state!==undefined))||
   (recovery==="ACCESS_ACTIVE"&&(!row.payment_verified||!row.entitlement_active))||
   (["ACCESS_REVOKED","ACCESS_EXPIRED"].includes(recovery)&&(!row.payment_verified||row.entitlement_active||!row.entitlement_id))||
   (recovery==="REFUNDED"&&!(row.payment_verified&&row.refund_state==="SUCCEEDED"&&row.refund_verified===true))||
   (recovery==="REFUND_PENDING"&&!["REQUESTED","SENT","PENDING","AMBIGUOUS"].includes(row.refund_state??""))||
   (recovery==="PAYMENT_NOT_VERIFIED"&&row.payment_verified)||
   (row.refund_state==="SUCCEEDED"&&row.refund_verified===true&&recovery!=="REFUNDED")||
   (["REQUESTED","SENT","PENDING","AMBIGUOUS"].includes(row.refund_state??"")&&recovery!=="REFUND_PENDING")||
   (row.entitlement_active&&!row.refund_state&&recovery!=="ACCESS_ACTIVE")) throw new Error("Восстановление доступа не подтверждено сервером.");
 }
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
// Signed exact and history reads can straddle a refund or access change.
// Never let an actionable stale projection override a denial from the other
// verified read. Return a whole canonical row, not a synthesized receipt.
export function reconcileBankOrderReadback(detail:BankStatus,projection:BankStatus):BankStatus{
 const exact=requireBankStatus(detail),latest=requireBankStatus(projection,exact.course_id,exact.order_id);
 if(exact.amount_minor!==latest.amount_minor||exact.currency!==latest.currency||Date.parse(exact.ordered_at)!==Date.parse(latest.ordered_at)||
  (exact.attempt_id&&latest.attempt_id&&exact.attempt_id!==latest.attempt_id))throw Error("Данные исходной покупки не совпадают.");
 const action=(row:BankStatus)=>row.next_action==="OPEN_COURSE"||row.next_action==="CONTINUE_CHECKOUT";
 if(exact.refund_verified&&latest.refund_verified&&exact.refund_id!==latest.refund_id)throw Error("Данные возврата не совпадают.");
 if(exact.refund_verified)return exact;
 if(latest.refund_verified)return latest;
 if(action(exact)&&!action(latest))return latest;
 if(!action(exact)&&action(latest))return exact;
 if(action(exact)&&action(latest)&&(exact.next_action!==latest.next_action||exact.entitlement_id!==latest.entitlement_id))
  throw Error("Состояние исходной покупки изменилось. Повторите проверку.");
 return exact;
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
 case "WAIT_ACCESS":return row.access_recovery_state?recoveryLabels[row.access_recovery_state]:"Оплата подтверждена; доступ ещё не подтверждён.";
 case "PAYMENT_FAILED":return "Оплата завершилась без подтверждения. Новая оплата не создаётся автоматически.";
 case "RECONCILE":return row.access_recovery_state==="REVIEW_REQUIRED"?recoveryLabels.REVIEW_REQUIRED:"Банк проверяет операцию. Не оформляйте повторную покупку.";
 default:return "Оплата не подтверждена. Проверяем состояние автоматически.";
 }
}

// Older clients may omit the field. Missing evidence is still unknown, never
// a fiscal receipt. A PSP webhook digest or payment confirmation is not one.
export function bankFiscalReceiptLabel(row:BankStatus):string|null{
 return row.payment_state==="SUCCEEDED"?"Фискальный чек не подтверждён в APGIC. Подтверждение оплаты не заменяет фискальный чек.":null;
}

// The historical order, not a catalog course or a device key, is the detail identity.
export function bankOrderDetailPath(order:string):string{
 if(!bankUUID.test(order))throw new Error("Некорректный номер покупки.");
 return "/v1/academy/bank/orders/"+encodeURIComponent(order);
}
export function bankOrderDetailLink(order:string):string{
 if(!bankUUID.test(order))throw new Error("Некорректный номер покупки.");
 return "/personal?course-order="+encodeURIComponent(order)+"#course-purchase-detail";
}
export function bankOrderCatalogLink(row:BankStatus):string|null{
 if(row.next_action!=="OPEN_COURSE"&&row.next_action!=="CONTINUE_CHECKOUT")return null;
 return "/academy?tab=catalog&course-order="+encodeURIComponent(row.order_id)+"#course-"+encodeURIComponent(row.course_id);
}
export function bankOrderDetails(row:BankStatus):string[]{
 const lines=[
  "Исходная покупка: "+(row.amount_minor/100).toLocaleString("ru-RU")+" ₽",
  "Дата заказа: "+new Date(row.ordered_at).toLocaleString("ru-RU"),
  bankOrderLabel(row),
  "Доступ к курсу: "+(row.entitlement_active?"подтверждён":"не подтверждён"),
 ];
 if(row.attempt_id)lines.push("Номер исходного заказа: "+row.order_id,"Номер попытки оплаты для поддержки: "+row.attempt_id);
 if(row.capture_confirmed_at)lines.push("Подтверждённое списание: "+new Date(row.capture_confirmed_at).toLocaleString("ru-RU"));
 if(row.access_recovery_state&&recoveryLabels[row.access_recovery_state]!==bankOrderLabel(row))lines.push(recoveryLabels[row.access_recovery_state]);
 if(row.refund_state==="SUCCEEDED")lines.push(row.refund_verified?"Возврат подтверждён сервером.":"Возврат ожидает сверки.");
 else if(row.refund_state!==undefined)lines.push("Возврат: "+(row.refund_state==="FAILED_TERMINAL"?"не подтверждён":"ожидает подтверждения"));
 const fiscal=bankFiscalReceiptLabel(row);if(fiscal)lines.push(fiscal);
 return lines;
}

// Historical purchase enrollment is conditional on the precise current
// order and entitlement. The separate route fails closed on older servers.
export type PurchasedEnrollment={id:string;identity_id:string;version_id:string;entitlement_id:string;state:"ACTIVE"|"COMPLETED";access_state:"ACTIVE";course_id?:string};
export function academyPurchaseEnrollmentPath(course:string):string{
 if(!bankUUID.test(course))throw Error("Некорректный курс.");
 return "/v1/academy/courses/"+encodeURIComponent(course)+"/enroll-purchase";
}
export function academyPurchaseEnrollmentRequest(order:BankStatus,course:string,identity:string,version?:string){
 const exact=requireBankStatus(order,course,order.order_id);
 if(!bankUUID.test(identity)||exact.next_action!=="OPEN_COURSE"||!exact.entitlement_id)throw Error("Доступ по исходной покупке не подтверждён.");
 if(version!==undefined&&!bankUUID.test(version))throw Error("Некорректная версия курса.");
 return {path:academyPurchaseEnrollmentPath(course),body:{order_id:exact.order_id,entitlement_id:exact.entitlement_id,...(version?{version_id:version}:{})},headers:{"X-Checkout-Identity":identity}};
}
export function requirePurchasedEnrollment(value:unknown,order:BankStatus,identity:string,version?:string):PurchasedEnrollment{
 const row=value as PurchasedEnrollment|null;
 if(!row||!bankUUID.test(row.id)||!bankUUID.test(row.version_id)||row.identity_id!==identity||
  (version!==undefined&&row.version_id!==version)||row.entitlement_id!==order.entitlement_id||!bankUUID.test(row.entitlement_id)||row.access_state!=="ACTIVE"||
  !["ACTIVE","COMPLETED"].includes(row.state)||(row.course_id!==undefined&&row.course_id!==order.course_id))
  throw Object.assign(Error("Зачисление по исходной покупке не подтверждено. Проверьте раздел «Моё обучение»."),{status:403});
 return row;
}

// A historical order first reads its uniquely confirmed original enrollment.
// Only a genuinely absent receipt can begin a new, explicitly selected current
// version. A lost write acknowledgment recovers only that same version by GET.
export async function confirmPurchasedEnrollment(order:BankStatus,course:string,identity:string,current:()=>boolean,write:(input:ReturnType<typeof academyPurchaseEnrollmentRequest>)=>Promise<unknown>,read:(path:string,headers:Record<string,string>)=>Promise<unknown>,selectVersion:()=>Promise<string>):Promise<PurchasedEnrollment|null>{
 if(!current())return null;
 const historical=academyPurchaseEnrollmentRequest(order,course,identity);
 const readExact=(input:ReturnType<typeof academyPurchaseEnrollmentRequest>)=>read(input.path+"?"+new URLSearchParams(input.body),input.headers);
 try{
  const result=await readExact(historical);
  if(!current())return null;
  const enrollment=requirePurchasedEnrollment(result,order,identity);
  if(enrollment.course_id!==course)throw Error("Зачисление по исходной покупке не подтверждено.");
  return enrollment;
 }catch(error){
  if(!current())return null;
  // An old node or gateway can return an untyped 404 for this route.
  // Only the canonical Academy absence is proof that a first enrollment may start.
  const rejection=error as {status?:number;code?:string}|null;
  if(rejection?.status!==404||rejection.code!=="ACADEMY_NOT_FOUND")throw error;
 }
 const version=await selectVersion();
 if(!current())return null;
 const input=academyPurchaseEnrollmentRequest(order,course,identity,version);
 let result:unknown;
 try{result=await write(input);}catch(error){
  if(!current())return null;
  const status=(error as {status?:number}|null)?.status;
  if(typeof status==="number"&&status>=400&&status<500&&status!==408&&status!==429)throw error;
  try{result=await readExact(input);}catch(recovery){
   if(!current())return null;
   const code=(recovery as {status?:number}|null)?.status;
   if(code===401||code===403)throw recovery;
   throw Error("Зачисление пока не подтверждено. Проверьте раздел «Моё обучение»; повторная оплата не требуется.");
  }
 }
 if(!current())return null;
 const enrollment=requirePurchasedEnrollment(result,order,identity,version);
 if(enrollment.course_id!==course)throw Error("Зачисление по исходной покупке не подтверждено.");
 return enrollment;
}
