"use client";

import {ConsultationCheckoutReadinessView} from "../../src/consultation-checkout-readiness";
import {useEffect,useRef,useState} from "react";
import {describePayout,describeSettlement,reconciliationLabels,requireFinanceOrderStatus} from "../../../../packages/contracts/src/finance-order-status";
import type {FinanceOrderStatus} from "../../../../packages/contracts/src/generated/apgic-v1";

type Liquidity={observed_at:string;window_days:number;horizon_days:number;scope:string;items:{topic:string;source_measurements?:Record<string,number>;observed_mature_intent_fulfilled_percent?:number|null;observed_mature_intent_unfulfilled_percent?:number|null;confirmed_intents:number;booked_intents:number;eligible_specialists:number;bookable_specialists:number;free_slots:number;duty_specialists:number;gap_code:string;scale_eligible:boolean;scale_reason:string;missing_evidence:string[];observed_booking_share_percent?:number|null;observed_bookable_specialist_share_percent?:number|null;observed_unbooked_intent_share_percent?:number|null;observed_recently_completed_specialists?:number|null;observed_next_slot_median_minutes?:number|null;observed_next_slot_p95_minutes?:number|null;observed_response_p95_minutes?:number|null;observed_acceptance_p95_minutes?:number|null;observed_no_show_share_percent?:number|null;observed_cancellation_share_percent?:number|null;observed_captured_rub_minor?:string|null;observed_refunded_rub_minor?:string|null;observed_confirmed_complaints?:number|null;observed_confirmed_safety_incidents?:number|null;observed_pending_service_reports?:number|null;observed_matched_settlements?:number|null;observed_mismatched_settlements?:number|null;observed_reconciled_provider_fees_rub_minor?:string|null;observed_pending_settlements?:number|null;observed_attributed_variable_costs_rub_minor?:string|null;observed_orders_with_attributed_costs?:number|null;observed_unresolved_cost_entries?:number|null;observed_unresolved_cost_rub_minor?:string|null;attested_contribution_cohort_orders?:number|null;attested_contribution_reviewed_orders?:number|null;attested_contribution_rub_minor?:string|null;attested_contribution_percent?:number|null;observed_contribution_cohort_orders?:number|null;observed_contribution_measured_orders?:number|null;observed_contribution_residual_rub_minor?:string|null;observed_matched_platform_allocation_rub_minor?:string|null;observed_chargebacks_rub_minor?:string|null;observed_dispute_refunds_rub_minor?:string|null;observed_dispute_reversals_rub_minor?:string|null}[]};
type ScaleDecision={MarketCellID:string;PolicyVersion:string;EvidenceID:string;Eligible:boolean;ReasonCode:string;MissingSourceMetrics?:string[];SourceObservedAt?:string;SourceMeasurements?:Record<string,number>};
type BookingReport={id:string;booking_id:string;kind:string;created_at:string;reporter_role?:string};
type AcademyVersion={version_id:string;title:string;version_no:number;mappings:{topic:string;revoked:boolean}[]};
type CostPermission={provider_id:string;settlement_id:string;category:string;approved_at:string;revoked_at:string|null};
type Contribution={order_id:string;currency:string;status:string;contribution_minor:string|null;contribution_percent:string|null};
type NoShowReview={booking_id:string;booking_state:string;source_hash:string;ends_at:string;responsibility:string;basis:string;revision:number;source_set:Record<string,unknown>};
type BankPayoutObservation={payment_id:string;order_id:string;deal_id:string;init_status:string;init_reported_at:string;completed_reported_at?:string;rejected_reported_at?:string};
type PayoutReview={observed_candidates:number;next_cursor?:string;items:{instruction_id:string;order_id:string;amount_minor:string;currency:string;status:string;reason:string;reconciliation:string;dispatch_status?:string;dispatch_attempts?:number;bank_observation?:BankPayoutObservation}[]};
type Snapshot={capture_readback_queue?:{attempt_id:string;order_id:string;state:string;attempts:number;retry_after:string;reason:string;bank_confirmed_at?:string|null}[];payout_review_queue?:PayoutReview;refund_recovery_queue?:{refund_id:string;order_id:string;state:string;updated_at:string;policy_version:string;bank_refunded_at?:string|null}[];no_show_reviews?:NoShowReview[];professional_trust?:{specialist_id:string;topic_id:string;accepted_documents:number;completed_versions:number}[];booking_coverage_queue?:{booking_id:string;updated_at:string}[];finance_contributions?:Contribution[];finance_cost_permissions?:CostPermission[];academy_market_versions?:AcademyVersion[];booking_report_queue?:BookingReport[];market_scale_decisions?:ScaleDecision[];market_liquidity?:Liquidity;market_liquidity_history?:Liquidity[];observed_at:string;database:string;workers:{name:string;status:string;last_seen:string|null;processed:number|null}[];counts:Record<string,number>;account_email_delivery?:{window_hours:number;last_attempt_at:string|null;accepted:number;failed:number}};
const names:Record<string,string>={"outbox":"Доставка событий","calendar":"Календарь","finance-settlement":"Финансовые расчёты","finance-payout-recovery":"Восстановление решений о выплатах","finance-refunds":"Банковские возвраты","finance-refund-recovery":"Восстановление подтверждений возврата","finance-refund-readback":"Независимая сверка возвратов","waitlist-email":"Email листа ожидания","finance-capture-recovery":"Восстановление подтверждений оплаты","finance-entitlement-recovery":"Восстановление оплаченного доступа","finance-capture-readback":"Независимая сверка оплаты","finance-bank-reference-recovery":"Восстановление банковских идентификаторов","finance-reconciliation":"Сверка финансов","live-reminders":"Напоминания мероприятий","market-liquidity":"Сбор ликвидности рынка"};
const payoutDispatch:Record<string,string>={AUTHORIZATION_BLOCKED:"Выплата не разрешена: поручение не отправлено",AUTHORIZATION_CHANGED_REFRESH:"Решение изменилось при чтении; обновите мониторинг",INSTRUCTION_EVENT_MISSING:"Событие поручения не найдено",DELIVERY_PENDING:"Поручение ожидает доставки",DELIVERY_RETRY_PENDING:"Доставка не завершена, ожидается повторная попытка",DELIVERY_RECEIPT_MISSING:"Доставка отмечена, но квитанция отсутствует",GATEWAY_RECEIPT_PENDING_ACK:"Шлюз принял поручение, отметка доставки ожидается",GATEWAY_RECEIPT_CONFIRMED:"Квитанция внутреннего шлюза подтверждена"};
const payoutBlockedBeforeDispatch:Record<string,string>={PAYOUT_SETTLEMENT_EVIDENCE_MISSING:"Нет подтверждения расчёта от провайдера",PAYOUT_PROVIDER_ELIGIBILITY_NOT_CONFIRMED:"Провайдер не подтвердил условия выплаты",PAYOUT_PROVIDER_CAPABILITY_MISSING:"У провайдера нет возможности выплаты",PAYOUT_REFUND_BLOCKED:"Выплата приостановлена из-за возврата"};
const states:Record<string,string>={OK:"Цикл завершён",ERROR:"Ошибка цикла",DISABLED:"Отключено",STALE:"Нет свежих данных",UNKNOWN:"Нет наблюдений"};
const counts:Record<string,string>={capture_bank_confirmed_webhook_missing:"При предыдущем опросе банк сообщил CONFIRMED, требуется подписанное уведомление",refund_bank_confirmed_webhook_missing:"Банк подтвердил возврат, требуется подписанное уведомление",waitlist_email_uncertain:"Email с неопределённым результатом отправки",refund_proof_recovery_pending:"Возвраты с сохранённым банковским доказательством",capture_proof_recovery_pending:"Подписанные уведомления об оплате ожидают обработки",bank_reference_recovery_pending:"Платежи без банковского идентификатора",finance_settlement_held:"Расчёты с блокировками",finance_payout_refund_blocked:"Выплаты, заблокированные возвратами",finance_bank_deal_settlements:"Расчёты с банковской сделкой",finance_bank_deal_payout_unconfirmed:"Банковские сделки без подтверждённой выплаты",finance_settlement_retry_pending:"Расчёты в очереди повторной проверки",finance_open_discrepancies:"Открытые финансовые расхождения",live_event_late_refund_requested:"Полные возвраты за закрытые резервы мероприятий ожидают отправки",live_event_late_refund_uncertain:"Возвраты за закрытые резервы мероприятий ожидают банковского подтверждения",live_event_organizer_refund_pending:"Возвраты из-за отменённых мероприятий без подтверждения банка",refund_requested_old:"Неотправленные возвраты старше 15 минут",booking_confirmed_safety_incidents:"Подтверждённые инциденты безопасности",booking_complaints:"Полученные жалобы",booking_technical_reports:"Запросы разбора подтверждённого технического сбоя",booking_safety_reports:"Сообщения о безопасности (не подтверждённые инциденты)",outbox_pending:"Ожидающие события",outbox_failed:"События с попытками",outbox_old:"События старше 5 минут",calendar_failed:"Ошибки календаря",notification_unconfirmed:"Неподтверждённые уведомления",refund_notices_transport_blocked:"Уведомления о возвратах без подключённой доставки",subscription_notices_transport_blocked:"Исторические уведомления подписок без подключённой доставки",academy_learning_notices_transport_blocked:"Исторические учебные уведомления без внешней доставки",academy_order_notices_transport_blocked:"Исторические уведомления о заказах Academy без подключённой доставки",payment_uncertain:"Платежи на сверку",refund_uncertain:"Возвраты на сверку",connector_degraded:"Деградация интеграций",consultation_recovering:"Восстанавливаемые консультации",deletion_delayed:"Задержанные удаления"};

function BankPayoutEvidence({observation}:{observation?:BankPayoutObservation}){
 if(!observation)return <span>Исходящий PaymentID не подтверждён</span>;
 return <><p>Исходящий PaymentID: <code>{observation.payment_id}</code></p>
 <p>OrderID: <code>{observation.order_id}</code> · Сделка: <code>{observation.deal_id}</code></p>
 <p>Подписанное наблюдение INIT: {observation.init_status} · {observation.init_reported_at}</p>
 {observation.completed_reported_at&&<p>Наблюдение GetState: COMPLETED · {observation.completed_reported_at}</p>}
 {observation.rejected_reported_at&&<p>Наблюдение GetState: REJECTED · {observation.rejected_reported_at}</p>}
 {!observation.completed_reported_at&&!observation.rejected_reported_at&&<p>Финальный GetState ещё не получен</p>}
 {observation.completed_reported_at&&observation.rejected_reported_at&&<p role="status">Два противоречивых наблюдения; выплата не подтверждена</p>}
 <small>Это сохранённые сведения провайдера, не новый запрос в банк. Сверяйте по исходящему PaymentID, не отправляйте выплату повторно.</small></>;
}

type PayoutReadback={instruction_id:string;order_id:string;observed_at:string;status:FinanceOrderStatus;bank_observation?:BankPayoutObservation};
const payoutUUID=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

function ExactPayoutReadback(){
 const [instruction,setInstruction]=useState("");
 const [result,setResult]=useState<PayoutReadback|null>(null);
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 const request=useRef<AbortController|null>(null);
 const expiry=useRef<number|null>(null);
 function reset(){
  request.current?.abort();request.current=null;
  if(expiry.current!==null)window.clearTimeout(expiry.current);expiry.current=null;
  setResult(null);setBusy(false);setError("");
 }
 useEffect(()=>{
  const clear=()=>{if(document.visibilityState!=="visible")reset();};
  document.addEventListener("visibilitychange",clear);
  return ()=>{request.current?.abort();request.current=null;document.removeEventListener("visibilitychange",clear);if(expiry.current!==null)window.clearTimeout(expiry.current);};
 },[]);
 async function read(){
  const id=instruction.trim().toLowerCase();
  if(!payoutUUID.test(id))return;
  reset();
  const controller=new AbortController();request.current=controller;setBusy(true);
  const timeout=window.setTimeout(()=>controller.abort(),8000);
  try{
   const response=await fetch("/v1/admin/finance/payouts/"+encodeURIComponent(id),{credentials:"include",cache:"no-store",signal:controller.signal});
   if(!response.ok)throw new Error(response.status===403||response.status===401?"Нет полномочий.":response.status===404?"Расчёт не найден. Это не подтверждает выплату.":"Статус выплаты недоступен.");
   const data=await response.json() as PayoutReadback;
   if(data.instruction_id!==id||!payoutUUID.test(data.order_id)||!Number.isFinite(Date.parse(data.observed_at)))throw new Error("Сервер не подтвердил точный расчёт.");
   const status=requireFinanceOrderStatus(data.status,data.order_id);
   const bank=data.bank_observation;
   if(bank&&(!/^[1-9]\d*$/.test(bank.payment_id)||typeof bank.order_id!=="string"||!bank.order_id||
    typeof bank.deal_id!=="string"||!bank.deal_id||typeof bank.init_status!=="string"||!bank.init_status||
    !Number.isFinite(Date.parse(bank.init_reported_at))||
    (bank.completed_reported_at!==undefined&&!Number.isFinite(Date.parse(bank.completed_reported_at)))||
    (bank.rejected_reported_at!==undefined&&!Number.isFinite(Date.parse(bank.rejected_reported_at)))))throw new Error("Банковские сведения не подтверждены.");
   if(status.payout_status==="PROVIDER_PAID_OUT"&&bank&&(!bank.completed_reported_at||bank.rejected_reported_at))throw new Error("Получены противоречивые сведения о выплате.");
   if(request.current===controller&&!controller.signal.aborted){
    setResult({...data,status});
    // Expire based on received time, not the browser's wall-clock offset.
    expiry.current=window.setTimeout(()=>{setResult(null);expiry.current=null;setError("Проверка устарела. Обновите статус.");},60000);
   }
  }catch(e){if(request.current===controller)setError(controller.signal.aborted?"Не удалось подтвердить статус вовремя.":e instanceof Error?e.message:"Не удалось подтвердить статус.");}
  finally{window.clearTimeout(timeout);if(request.current===controller){request.current=null;setBusy(false);}}
 }
 return <section aria-label="Точный статус выплаты">
  <h3>Проверить конкретную выплату</h3><p>Даже если расчёт исчез из очереди, запрашивайте его по идентификатору. Это чтение сохранённых подтверждений, не отправка денег и не новый запрос в банк.</p>
  <form onSubmit={e=>{e.preventDefault();void read();}}>
   <label>Идентификатор расчёта <input value={instruction} onChange={e=>{reset();setInstruction(e.target.value);}} autoComplete="off" /></label>
   <button type="submit" disabled={busy||!payoutUUID.test(instruction.trim())}>{busy?"Проверяем…":"Проверить выплату"}</button>
  </form>
  {error&&<p role="alert">{error}</p>}
  {result&&<div role="status"><p>Расчёт: <code>{result.instruction_id}</code> · заказ: <code>{result.order_id}</code></p>
   <p>Проверено в APGIC: {new Date(result.observed_at).toLocaleString("ru-RU")}</p>
   <p>{describeSettlement(result.status)}</p><p>{describePayout(result.status)}</p><p>{reconciliationLabels[result.status.reconciliation_outcome]}</p>
   <BankPayoutEvidence observation={result.bank_observation}/>
  </div>}
 </section>;
}

export function OperationsPanel(){
 const [snapshot,setSnapshot]=useState<Snapshot|null>(null);
 const [error,setError]=useState("");
 const [revision,setRevision]=useState(0);
 const [payoutPages,setPayoutPages]=useState<string[]>([""]);
 const payoutAfter=payoutPages[payoutPages.length-1];
 function movePayoutPage(pages:string[]){setSnapshot(null);setError("");setPayoutPages(pages);}
 useEffect(()=>{
  const controller=new AbortController();
  let active=false;
  async function load(){
   if(active||controller.signal.aborted)return;
   active=true;
   try{
    const response=await fetch("/v1/admin/operations"+(payoutAfter?"?payout_after="+encodeURIComponent(payoutAfter):""),{credentials:"include",cache:"no-store",signal:controller.signal});
    if(!response.ok)throw new Error(response.status===403?"Нет полномочий.":"Мониторинг недоступен; состояние платформы неизвестно.");
    const result=await response.json() as Snapshot;
    if(!controller.signal.aborted){setSnapshot(result);setError("");}
   }catch(e){if(!controller.signal.aborted){setSnapshot(null);setError(e instanceof Error?e.message:"Нет данных.");}}
   finally{active=false;}
  }
  void load();const timer=setInterval(()=>{if(document.visibilityState==="visible")void load();},60000);
  return ()=>{clearInterval(timer);controller.abort();};
 },[revision,payoutAfter]);
 return <section aria-label="Мониторинг и аварийные операции"><h2>Мониторинг и аварийные операции</h2><ConsultationCheckoutReadinessView admin/>
 <button onClick={()=>setRevision(n=>n+1)}>Обновить мониторинг</button>
 {error&&<p role="alert">{error}</p>}
 {!snapshot&&!error&&<p role="status">Загрузка мониторинга…</p>}
 {snapshot&&<><p>API и PostgreSQL ответили. Снимок: {new Date(snapshot.observed_at).toLocaleString("ru-RU")}. Это не подтверждение доступности всех внешних провайдеров.</p>
 <div style={{overflowX:"auto"}}><table><thead><tr><th>Исполнитель</th><th>Состояние</th><th>Последнее наблюдение</th><th>Обработано за цикл</th></tr></thead><tbody>
 {snapshot.workers.map(w=><tr key={w.name}><td>{names[w.name]??w.name}</td><td>{states[w.status]??w.status}</td><td>{w.last_seen?new Date(w.last_seen).toLocaleString("ru-RU"):"—"}</td><td>{w.processed??"—"}</td></tr>)}</tbody></table></div>
 <dl style={{display:"grid",gridTemplateColumns:"repeat(auto-fit,minmax(180px,1fr))",gap:"16px"}}>{Object.entries(counts).map(([k,label])=><div key={k}><dt>{label}</dt><dd>{snapshot.counts[k]??"—"}</dd></div>)}</dl>
 <section aria-label="Выплаты, требующие сверки"><h3>Выплаты, требующие сверки</h3>
 <p>Здесь видны неразрешённые выплаты и отправленные поручения без проверенного банковского подтверждения. Не отправляйте выплату повторно: сверяйте её с провайдером. Квитанция внутреннего шлюза не подтверждает выплату банком.</p>
 {snapshot.payout_review_queue?<><p>Кандидатов на этой и следующих страницах: {snapshot.payout_review_queue.observed_candidates}. Показано: {snapshot.payout_review_queue.items.length} (до 20).</p>
 {snapshot.payout_review_queue.items.length?<div style={{overflowX:"auto"}}><table><thead><tr><th>Расчёт</th><th>Заказ</th><th>Сумма в минорных единицах</th><th>Состояние выплаты</th><th>Доставка поручения</th><th>Банковские сведения для сверки</th><th>Причина</th><th>Сверка</th></tr></thead><tbody>{snapshot.payout_review_queue.items.map(p=><tr key={p.instruction_id}><td>{p.instruction_id}</td><td>{p.order_id}</td><td>{p.amount_minor} {p.currency}</td><td>{p.status==="INSTRUCTED"?"Ожидает подтверждения провайдера":p.status==="BLOCKED"?"Заблокирована / требует проверки":p.status}</td><td>{payoutDispatch[p.dispatch_status??""]??"Нет подтверждённых данных о доставке"}{typeof p.dispatch_attempts==="number"&&<><br/>Попыток: {p.dispatch_attempts}</>}</td><td><BankPayoutEvidence observation={p.bank_observation}/></td><td>{p.reason==="PAYOUT_BANK_FINAL_STATUS_CONFLICT"?"Противоречивые финальные статусы банка; проверить исходные банковские сведения":payoutBlockedBeforeDispatch[p.reason]?<>{payoutBlockedBeforeDispatch[p.reason]}<br/><small>{p.reason}</small></>:p.reason||"Нет подтверждённой причины"}</td><td>{p.reconciliation}</td></tr>)}</tbody></table></div>:<p>Нет записей для показа. Это не подтверждает полноту банковских данных.</p>}
 {payoutPages.length>1&&<button onClick={()=>movePayoutPage(payoutPages.slice(0,-1))}>Предыдущая страница выплат</button>}
 {snapshot.payout_review_queue.next_cursor&&<button onClick={()=>movePayoutPage([...payoutPages,snapshot.payout_review_queue!.next_cursor!])}>Следующая страница выплат</button>}
 </>:<p>Нет данных об очереди.</p>}</section>
 <ExactPayoutReadback/>
 <section><h3>Платежи без банковского уведомления</h3><p>GetState не выдаёт доступ и не разрешает создание нового платежа. Результат предыдущего опроса без подписанного уведомления требует сверки. Показаны до 100 активных попыток; отсутствие записи не подтверждает оплату.</p><p><a href="/finance/operations">Проверить точную попытку с полномочиями финансового оператора и MFA</a> (по ID попытки).</p>{snapshot.capture_readback_queue?.length?<table><thead><tr><th>Попытка</th><th>Заказ</th><th>Локальный статус</th><th>Проверки</th><th>Причина</th><th>Предыдущий опрос: CONFIRMED</th></tr></thead><tbody>{snapshot.capture_readback_queue.map(r=><tr key={r.attempt_id}><td>{r.attempt_id}</td><td>{r.order_id}</td><td>{r.state}</td><td>{r.attempts}</td><td>{({CONFIRMED_WEBHOOK_MISSING:"Требуется подписанное уведомление",CHECKS_EXHAUSTED:"Лимит проверок исчерпан",CHECK_INTERRUPTED:"Проверка прервана",BANK_CONFIGURATION_UNAVAILABLE:"Недоступна конфигурация банка",NO_CONFIRMED_READBACK:"Нет подтверждённого ответа",CHECKING:"Проверка",NOT_CHECKED:"Ожидает проверки"} as Record<string,string>)[r.reason]??"Неизвестно"}</td><td>{r.bank_confirmed_at?new Date(r.bank_confirmed_at).toLocaleString("ru-RU"):"Нет подтверждения"}</td></tr>)}</tbody></table>:<p>{snapshot.capture_readback_queue?"Нет записей в очереди.":"Нет данных об очереди."}</p>}</section>
 <section><h3>Возвраты, требующие сверки</h3><p>Запись в этой очереди не разрешает повторную отправку Cancel.</p>{snapshot.refund_recovery_queue?.length?<table><thead><tr><th>Возврат</th><th>Заказ</th><th>Состояние</th><th>Обновлено</th><th>Политика</th><th>GetState REFUNDED</th></tr></thead><tbody>{snapshot.refund_recovery_queue.map(r=><tr key={r.refund_id}><td>{r.refund_id}{["live-event-late-capture-v1","live-event-organizer-cancellation-v1"].includes(r.policy_version)&&payoutUUID.test(r.refund_id)&&<p><a href={"/finance/operations#live-refund="+encodeURIComponent(r.refund_id)}>Проверить точный возврат (MFA)</a></p>}</td><td>{r.order_id}</td><td>{r.state}</td><td>{new Date(r.updated_at).toLocaleString("ru-RU")}</td><td>{r.policy_version}</td><td>{r.bank_refunded_at?new Date(r.bank_refunded_at).toLocaleString("ru-RU"):"Нет подтверждения"}</td></tr>)}</tbody></table>:<p>{snapshot.refund_recovery_queue?"Нет записей в очереди.":"Нет данных об очереди."}</p>}</section>
 <section><h3>Профессиональная компетентность</h3>{snapshot.professional_trust?.length?<table><thead><tr><th>Специалист</th><th>Направление</th><th>Проверенные документы</th><th>Курсы Academy</th></tr></thead><tbody>{snapshot.professional_trust.map(t=><tr key={t.specialist_id+":"+t.topic_id}><td>{t.specialist_id}</td><td>{t.topic_id}</td><td>{t.accepted_documents}</td><td>{t.completed_versions}</td></tr>)}</tbody></table>:<p>Нет доступных подтверждённых данных.</p>}</section>
 <NoShowReviewPanel items={snapshot.no_show_reviews??[]} onDone={()=>setRevision(n=>n+1)}/>
 <BookingCoverageReview items={snapshot.booking_coverage_queue??[]} onDone={()=>setRevision(n=>n+1)}/>
 <section aria-label="Ликвидность marketplace"><h3>Ликвидность marketplace</h3>
 {snapshot.market_liquidity?<><p>Подтверждённые запросы за {snapshot.market_liquidity.window_days} дней; свободные слоты на {snapshot.market_liquidity.horizon_days} дней. РФ, онлайн, взрослые.</p>
 <div style={{overflowX:"auto"}}><table><thead><tr><th>Направление</th><th>Запросы</th><th>Запросы с записью</th><th>Допущено специалистов</th><th>Со свободным временем</th><th>Слоты</th><th>Дежурные</th><th>Диагностика</th><th>Масштабирование</th></tr></thead><tbody>
 {snapshot.market_liquidity.items.map(v=><tr key={v.topic}><td>{v.topic}</td><td>{v.confirmed_intents}</td><td>{v.booked_intents}</td><td>{v.eligible_specialists}</td><td>{v.bookable_specialists}</td><td>{v.free_slots}</td><td>{v.duty_specialists}</td><td>{v.gap_code}<details><summary>Измеренные показатели</summary><p>Подтверждённые жалобы за 30 дней по дате решения: {v.observed_confirmed_complaints??"Нет данных"}</p><p>Подтверждённые инциденты за 30 дней по дате решения: {v.observed_confirmed_safety_incidents??"Нет данных"}</p><p>Нерассмотренные обращения за весь период: {v.observed_pending_service_reports??"Нет данных"}</p><p>Количество зарегистрированных случаев не подтверждает полноту наблюдения или безопасность рынка.</p><p>Подтверждённые списания (коп.): {v.observed_captured_rub_minor??"Нет проводок"}</p><p>Подтверждённые возвраты (коп.): {v.observed_refunded_rub_minor??"Нет проводок"}</p><p>Расчёты, созданные за 30 дней, по последней сверке: совпало {v.observed_matched_settlements??"Нет данных"}, расхождения {v.observed_mismatched_settlements??"Нет данных"}, без сверки {v.observed_pending_settlements??"Нет данных"}.</p><p>Распределённая платформе сумма по совпавшим сверкам (коп., не чистая прибыль): {v.observed_matched_platform_allocation_rub_minor??"Нет данных"}</p><p>Комиссии провайдера по совпавшим сверкам (коп.): {v.observed_reconciled_provider_fees_rub_minor??"Нет данных"}</p><p>Чарджбэки (коп.): {v.observed_chargebacks_rub_minor??"Нет проводок"}; возвраты по спорам: {v.observed_dispute_refunds_rub_minor??"Нет проводок"}; обратные корректировки: {v.observed_dispute_reversals_rub_minor??"Нет проводок"}.</p><p>Подтверждённые привязанные переменные расходы (коп.): {v.observed_attributed_variable_costs_rub_minor??"Нет подтверждённых записей"}; заказов с расходами: {v.observed_orders_with_attributed_costs??"Нет данных"}. Отсутствие записей не означает нулевые расходы.</p><p>Расходные проводки без подтверждённой привязки: {v.observed_unresolved_cost_entries??"Нет данных"}; сумма (коп.): {v.observed_unresolved_cost_rub_minor??"Нет проводок"}. Даже отсутствие непривязанных проводок не подтверждает полноту внешних расходов.</p><p>Диагностический остаток (коп., не маржа): {v.observed_contribution_residual_rub_minor??"Не измерен"}; пригодных для расчёта заказов: {v.observed_contribution_measured_orders??"Нет данных"} из {v.observed_contribution_cohort_orders??"Нет данных"}. Расчёт вычитает всю комиссию провайдера и зарегистрированные прямые расходы из распределённой платформе суммы, без утверждения о конечном плательщике комиссии.</p><p>Маржинальность по проверенным комплектам документов (заказы с подтверждённой оплатой за 30 дней): {v.attested_contribution_percent==null?"Не установлена":v.attested_contribution_percent.toFixed(2)+"%"}; остаток (коп.): {v.attested_contribution_rub_minor??"Не установлен"}; проверено {v.attested_contribution_reviewed_orders??"Нет данных"} из {v.attested_contribution_cohort_orders??"Нет данных"} расчётов. Показатель доступен только при полном покрытии этой когорты; не подтверждает полноту рынка и не разрешает масштабирование.</p><p>Потоки отражены раздельно, не суммируются с возвратами автоматически.</p><details><summary>Наблюдаемые источники: {Object.keys(v.source_measurements??{}).length} из 16 (не производственный допуск)</summary><p>Зрелые однозначные запросы (7–30 дней): выполнено {v.observed_mature_intent_fulfilled_percent?.toFixed(2)??"нет данных"}%; не выполнено {v.observed_mature_intent_unfulfilled_percent?.toFixed(2)??"нет данных"}%. Не является подтверждением закрытия спроса.</p><dl>{Object.entries(v.source_measurements??{}).map(([name,value])=><div key={name}><dt>{name}</dt><dd>{value.toFixed(2)}</dd></div>)}</dl></details><p>Неявки среди завершённых и неявок: {v.observed_no_show_share_percent==null?"Нет данных":v.observed_no_show_share_percent.toFixed(1)+"%"}</p><p>Отмены среди завершённых, неявок и отмен: {v.observed_cancellation_share_percent==null?"Нет данных":v.observed_cancellation_share_percent.toFixed(1)+"%"}</p><p>Специалистов с завершёнными консультациями за 30 дней: {v.observed_recently_completed_specialists??"Нет данных"}. Доля специалистов с доступными слотами: {v.observed_bookable_specialist_share_percent==null?"Нет данных":v.observed_bookable_specialist_share_percent.toFixed(1)+"%"}.</p><p>Ближайший свободный слот по специалистам (мин., медиана / P95): {v.observed_next_slot_median_minutes?.toFixed(1)??"Нет данных"} / {v.observed_next_slot_p95_minutes?.toFixed(1)??"Нет данных"}. Только специалисты со свободным слотом в ближайшие 7 дней.</p><p>Запросы без наблюдаемой записи: {v.observed_unbooked_intent_share_percent==null?"Нет данных":v.observed_unbooked_intent_share_percent.toFixed(1)+"%"} (не окончательно потерянный спрос).</p><p>Доля запросов с записью: {v.observed_booking_share_percent==null?"Нет данных":v.observed_booking_share_percent.toFixed(1)+"%"}</p><p>P95 ответов дежурных: {v.observed_response_p95_minutes==null?"Нет данных":v.observed_response_p95_minutes.toFixed(2)+" мин"}</p><p>P95 принятия дежурными: {v.observed_acceptance_p95_minutes==null?"Нет данных":v.observed_acceptance_p95_minutes.toFixed(2)+" мин"}</p></details></td><td>{v.scale_eligible?"Разрешено":"Не разрешено"} · {v.scale_reason}<details><summary>Недостающие доказательства</summary>{v.missing_evidence.join(", ")}</details></td></tr>)}</tbody></table></div></>:<p>Наблюдения недоступны. Готовность к масштабированию не подтверждена.</p>}
 {snapshot.market_liquidity_history&&<details><summary>История наблюдений за 7 дней ({snapshot.market_liquidity_history.length})</summary><p>Первое фактическое наблюдение каждого часа, собранное штатным фоновым исполнителем. Пропущенные часы не заполнены искусственно.</p><div style={{overflowX:"auto"}}><table><thead><tr><th>Время</th><th>Направление</th><th>Запросы</th><th>Записи</th><th>Свободные слоты</th><th>Решение</th></tr></thead><tbody>{snapshot.market_liquidity_history.flatMap(h=>h.items.map(v=><tr key={h.observed_at+v.topic}><td>{new Date(h.observed_at).toLocaleString("ru-RU")}</td><td>{v.topic}</td><td>{v.confirmed_intents}</td><td>{v.booked_intents}</td><td>{v.free_slots}</td><td>{v.scale_reason}</td></tr>))}</tbody></table></div></details>}
 </section>
 <section aria-label="Производственные решения MarketCell"><h3>Производственные решения MarketCell</h3><p>Отдельно от тематической диагностики. Отсутствие решения не означает разрешение масштабирования.</p>
 {snapshot.market_scale_decisions?.length?<div style={{overflowX:"auto"}}><table><thead><tr><th>MarketCell</th><th>Политика</th><th>Доказательство</th><th>Допуск</th></tr></thead><tbody>{snapshot.market_scale_decisions.map(d=><tr key={d.MarketCellID}><td>{d.MarketCellID}</td><td>{d.PolicyVersion}</td><td>{d.EvidenceID||"Нет"}{d.SourceObservedAt?<div>{d.SourceObservedAt}</div>:null}{d.SourceMeasurements?<details><summary>Сохранённые измерения</summary>{Object.entries(d.SourceMeasurements).map(([name,value])=><div key={name}>{name}: {value.toFixed(2)}</div>)}</details>:null}</td><td>{d.Eligible?"Разрешено":"Заблокировано"} · {d.ReasonCode}{d.MissingSourceMetrics?.length?<details><summary>Неподтверждённые источники: {d.MissingSourceMetrics.length}</summary>{d.MissingSourceMetrics.join(", ")}</details>:null}</td></tr>)}</tbody></table></div>:<p>Нет доступных утверждённых решений. Масштабирование не подтверждено.</p>}
 </section>
 <FinanceContributionReview items={snapshot.finance_contributions??[]} onDone={()=>setRevision(n=>n+1)}/>
 <ProviderCostPermissions items={snapshot.finance_cost_permissions??[]} onDone={()=>setRevision(n=>n+1)}/>
 <section aria-label="Соответствие курсов компетенциям"><h3>Academy: соответствие компетенциям</h3>{snapshot.academy_market_versions?.length?snapshot.academy_market_versions.map(v=><AcademyMapping key={v.version_id} version={v} onDone={()=>setRevision(n=>n+1)}/>):<p>Нет опубликованных версий для проверки.</p>}</section>
 <section aria-label="Рассмотрение обращений"><h3>Очередь обращений</h3>{snapshot.booking_report_queue?.length?snapshot.booking_report_queue.map(r=><ReportReview key={r.id} report={r} onDone={()=>setRevision(n=>n+1)}/>):<p>Нет ожидающих рассмотрения обращений.</p>}</section>
 <section aria-label="Доставка писем аккаунта"><h3>Доставка писем аккаунта</h3>
 {snapshot.account_email_delivery?<><p>Последние 24 часовых интервала · SMTP, не подтверждение получения письма.</p><dl style={{display:"grid",gridTemplateColumns:"repeat(auto-fit,minmax(180px,1fr))",gap:"16px"}}><div><dt>Принято SMTP</dt><dd>{snapshot.account_email_delivery.accepted}</dd></div><div><dt>Ошибки отправки</dt><dd>{snapshot.account_email_delivery.failed}</dd></div><div><dt>Последняя попытка</dt><dd>{snapshot.account_email_delivery.last_attempt_at?new Date(snapshot.account_email_delivery.last_attempt_at).toLocaleString("ru-RU"):"Нет наблюдений"}</dd></div></dl>{snapshot.account_email_delivery.failed>0&&<p role="status">Зафиксированы ошибки отправки. Проверьте SMTP и журналы сервиса. Пользователь может повторно запросить письмо.</p>}</>:<p>Нет данных о доставке.</p>}
 </section>
 <p>Для безопасного повтора откройте реестр событий или календаря. Платежи, возвраты и уведомления с неопределённым исходом требуют сверки; повторное отправление не разрешено.</p></>}
 </section>;
}

export function RetryOperation({kind,id,onDone,onClose}:{kind:string;id:string;onDone:()=>void;onClose:()=>void}){
 const [reason,setReason]=useState("");const [code,setCode]=useState("");const [busy,setBusy]=useState(false);const [error,setError]=useState("");const lock=useRef(false);
 async function submit(){
  if(lock.current||reason.trim().length<3||!/^\d{6}$/.test(code))return;
  lock.current=true;setBusy(true);setError("");
  try{
   const response=await fetch("/v1/admin/operations/"+encodeURIComponent(kind)+"/"+encodeURIComponent(id)+"/retry",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({reason:reason.trim(),code})});
   if(!response.ok)throw new Error(response.status===409?"Операция уже обработана, поставлена в очередь или недоступна для повтора.":response.status===403?"Нет полномочий или код недействителен.":"Не удалось установить приоритет.");
   onDone();
  }catch(e){setError(e instanceof Error?e.message:"Ошибка операции.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 return <section aria-label="Повтор операции"><h3>Приоритетный повтор {id}</h3><p>Исходный идентификатор и история сохраняются. Штатный обработчик проверит допустимость и порядок исполнения; подтверждение не означает успешную доставку.</p>
 <label>Причина <input value={reason} onChange={e=>setReason(e.target.value)} maxLength={500} disabled={busy}/></label>
 <label>Одноразовый код <input value={code} onChange={e=>setCode(e.target.value)} inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy}/></label>
 {error&&<p role="alert">{error}</p>}
 <button disabled={busy||reason.trim().length<3||!/^\d{6}$/.test(code)} onClick={()=>void submit()}>Подтвердить повтор</button><button disabled={busy} onClick={onClose}>Отмена</button></section>;
}

function ReportReview({report,onDone}:{report:BookingReport;onDone:()=>void}){
 const [outcome,setOutcome]=useState("");const [reason,setReason]=useState("");const [code,setCode]=useState("");const [busy,setBusy]=useState(false);const [error,setError]=useState("");
 async function submit(){
  if(busy||!outcome||reason.trim().length<3||!/^\d{6}$/.test(code))return;
  setBusy(true);setError("");
  try{
   const response=await fetch("/v1/admin/booking-service-reports/"+encodeURIComponent(report.id)+"/decision",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({outcome,reason:reason.trim(),code})});
   if(!response.ok)throw new Error("Решение не сохранено.");
   onDone();
  }catch{setError("Решение не подтверждено. Обновите очередь.");}
  finally{setCode("");setBusy(false);}
 }
 return <div><p>{report.kind==="SAFETY_REPORT"?"Сообщение о безопасности":report.kind==="TECHNICAL_FAILURE"?"Разбор технического сбоя":"Жалоба"} · {report.reporter_role==="SPECIALIST"?"Специалист":report.reporter_role==="CLIENT"?"Клиент":"Роль не указана"} · запись {report.booking_id} · {new Date(report.created_at).toLocaleString("ru-RU")}</p><p>Решение только после независимой проверки. Укажите основание без медицинских данных.</p><label>Результат <select value={outcome} onChange={e=>setOutcome(e.target.value)} disabled={busy}><option value="">Выберите</option><option value="CONFIRMED">Подтверждено</option><option value="NOT_CONFIRMED">Не подтверждено</option></select></label><label>Основание <input value={reason} onChange={e=>setReason(e.target.value)} maxLength={500} disabled={busy}/></label><label>Код <input value={code} onChange={e=>setCode(e.target.value)} autoComplete="one-time-code" inputMode="numeric" maxLength={6} disabled={busy}/></label><button disabled={busy||!outcome||reason.trim().length<3||!/^\d{6}$/.test(code)} onClick={()=>void submit()}>Сохранить решение</button>{error&&<p role="alert">{error}</p>}</div>;
}

function AcademyMapping({version,onDone}:{version:AcademyVersion;onDone:()=>void}){
 const [topic,setTopic]=useState("anxiety"),[reason,setReason]=useState(""),[code,setCode]=useState(""),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const lock=useRef(false);
 const mapping=version.mappings.find(m=>m.topic===topic);
 async function submit(){
  if(lock.current||mapping?.revoked||reason.trim().length<3||!/^\d{6}$/.test(code))return;
  lock.current=true;setBusy(true);setError("");
  try{
   const response=await fetch("/v1/admin/academy-market-competencies/"+encodeURIComponent(version.version_id)+"/decision",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({topic,reason:reason.trim(),code,revoke:!!mapping})});
   if(!response.ok)throw new Error("Решение не подтверждено.");
   setReason("");onDone();
  }catch{setError("Решение не подтверждено. Проверьте права и обновите данные.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 return <div><h4>{version.title} · версия {version.version_no}</h4><p>Проверьте программу курса независимо. Решение не выдаёт профессиональный допуск.</p><label>Направление <select value={topic} onChange={e=>setTopic(e.target.value)} disabled={busy}>{["anxiety","sleep","relationships","career"].map(t=><option key={t}>{t}</option>)}</select></label><p>{mapping?.revoked?"Отозвано":mapping?"Утверждено":"Не утверждено"}</p><label>Основание <input value={reason} onChange={e=>setReason(e.target.value)} maxLength={500} disabled={busy}/></label><label>Одноразовый код <input value={code} onChange={e=>setCode(e.target.value)} maxLength={6} inputMode="numeric" autoComplete="one-time-code" disabled={busy}/></label><button disabled={busy||!!mapping?.revoked||reason.trim().length<3||!/^\d{6}$/.test(code)} onClick={()=>void submit()}>{mapping?"Отозвать":"Утвердить соответствие"}</button>{error&&<p role="alert">{error}</p>}</div>;
}

function ProviderCostPermissions({items,onDone}:{items:CostPermission[];onDone:()=>void}){
 const [provider,setProvider]=useState(""),[settlement,setSettlement]=useState(""),[category,setCategory]=useState("MEDIA"),[reason,setReason]=useState(""),[code,setCode]=useState(""),[revoke,setRevoke]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const lock=useRef(false);
 const uuid=/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/;
 const valid=uuid.test(provider)&&uuid.test(settlement)&&reason.trim().length>=10&&/^\d{6}$/.test(code);
 async function submit(){
  if(lock.current||!valid)return;
  lock.current=true;setBusy(true);setError("");
  try{
   const response=await fetch("/v1/admin/finance-provider-cost-permissions",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({provider_id:provider,settlement_id:settlement,category,reason:reason.trim(),code,revoke})});
   if(!response.ok)throw new Error("not confirmed");
   setReason("");onDone();
  }catch{setError("Решение не подтверждено. Проверьте полномочия, код и состояние разрешения.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 return <section aria-label="Расходные полномочия поставщиков"><h3>Расходные полномочия поставщиков</h3><p>Разрешение только на приём подписанных расходных документов по конкретному расчёту. Не даёт права списывать деньги. Отзыв окончательный.</p>
 <label>UUID поставщика <input value={provider} onChange={e=>setProvider(e.target.value.trim())} disabled={busy}/></label>
 <label>UUID расчёта <input value={settlement} onChange={e=>setSettlement(e.target.value.trim())} disabled={busy}/></label>
 <label>Категория <select value={category} onChange={e=>setCategory(e.target.value)} disabled={busy}>{["MEDIA","MESSAGING","ACQUISITION","OTHER_DIRECT"].map(c=><option key={c}>{c}</option>)}</select></label>
 <label>Решение <select value={revoke?"REVOKE":"APPROVE"} onChange={e=>setRevoke(e.target.value==="REVOKE")} disabled={busy}><option value="APPROVE">Утвердить</option><option value="REVOKE">Отозвать</option></select></label>
 <label>Основание <input value={reason} onChange={e=>setReason(e.target.value)} maxLength={500} disabled={busy}/></label>
 <label>Код подтверждения расходов <input value={code} onChange={e=>setCode(e.target.value)} maxLength={6} inputMode="numeric" autoComplete="one-time-code" disabled={busy}/></label>
 <button disabled={busy||!valid} onClick={()=>void submit()}>{revoke?"Отозвать полномочие":"Утвердить полномочие"}</button>{error&&<p role="alert">{error}</p>}
 <p>Последние 100 разрешений</p><ul>{items.map(p=><li key={p.provider_id+"/"+p.settlement_id+"/"+p.category}>{p.provider_id} · {p.settlement_id} · {p.category} · {p.revoked_at?"Отозвано":"Утверждено"} <button disabled={busy||!!p.revoked_at} onClick={()=>{setProvider(p.provider_id);setSettlement(p.settlement_id);setCategory(p.category);setRevoke(true);}}>Выбрать для отзыва</button></li>)}</ul></section>;
}

function FinanceContributionReview({items,onDone}:{items:Contribution[];onDone:()=>void}){
 const [order,setOrder]=useState(""),[document,setDocument]=useState(""),[reason,setReason]=useState(""),[code,setCode]=useState(""),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const lock=useRef(false);
 const chosen=items.find(i=>i.order_id===order);
 const valid=!!chosen&&chosen.status!=="SOURCE_EVIDENCE_INCOMPLETE"&&document.trim().length>=10&&reason.trim().length>=10&&/^\d{6}$/.test(code);
 async function submit(){
  if(lock.current||!valid)return;
  lock.current=true;setBusy(true);setError("");
  try{
   const response=await fetch("/v1/admin/finance-contribution/"+encodeURIComponent(order)+"/close",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({document_ref:document.trim(),reason:reason.trim(),code})});
   if(!response.ok)throw new Error("not confirmed");
   setDocument("");setReason("");onDone();
  }catch{setError("Закрытие не подтверждено. Обновите данные и проверьте документы и полномочия.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 return <section aria-label="Подтверждение маржинальности"><h3>Маржинальность по проверенному комплекту документов</h3><p>Остаток после прямых расходов и комиссии платформы; процент от распределённой платформе суммы. Не чистая прибыль и не автоматическое разрешение масштабирования. Проверьте полноту внешних документов, включая отсутствие расходов, прежде чем закрывать заказ.</p>
 <table><thead><tr><th>Заказ</th><th>Состояние</th><th>Остаток (мин. единицы валюты)</th><th>Доля</th></tr></thead><tbody>{items.map(i=><tr key={i.order_id}><td><button disabled={busy} onClick={()=>setOrder(i.order_id)}>{i.order_id}</button></td><td>{({SOURCE_EVIDENCE_INCOMPLETE:"Неполные доказательства",DOCUMENT_REVIEW_REQUIRED:"Требуется проверка документов",REVIEW_STALE:"Проверка устарела",DOCUMENT_REVIEWED:"Документы проверены"} as Record<string,string>)[i.status]??i.status}</td><td>{i.contribution_minor??"Неизвестно"} {i.currency}</td><td>{i.contribution_percent===null?"Неизвестно":i.contribution_percent+"%"}</td></tr>)}</tbody></table>
 <p>Выбранный заказ: {order||"Не выбран"}</p><label>Ссылка на проверенный комплект документов <input value={document} onChange={e=>setDocument(e.target.value)} maxLength={500} disabled={busy}/></label>
 <label>Основание подтверждения полноты <input value={reason} onChange={e=>setReason(e.target.value)} maxLength={500} disabled={busy}/></label>
 <label>Одноразовый код финансового закрытия <input value={code} onChange={e=>setCode(e.target.value)} maxLength={6} inputMode="numeric" autoComplete="one-time-code" disabled={busy}/></label>
 <button disabled={busy||!valid} onClick={()=>void submit()}>Подтвердить комплект расходов</button>{error&&<p role="alert">{error}</p>}</section>;
}

function BookingCoverageReview({items,onDone}:{items:{booking_id:string;updated_at:string}[];onDone:()=>void}){
 const [booking,setBooking]=useState(""),[document,setDocument]=useState(""),[reason,setReason]=useState(""),[code,setCode]=useState(""),[confirmed,setConfirmed]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const lock=useRef(false);
 const valid=items.some(b=>b.booking_id===booking)&&confirmed&&document.trim().length>=10&&reason.trim().length>=10&&/^\d{6}$/.test(code);
 async function submit(){
  if(lock.current||!valid)return;
  lock.current=true;setBusy(true);setError("");
  try{
   const response=await fetch("/v1/admin/bookings/"+encodeURIComponent(booking)+"/service-coverage",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({document_ref:document.trim(),reason:reason.trim(),code})});
   if(!response.ok)throw new Error(response.status===403?"Нет полномочий или код недействителен.":response.status===409?"Источники не готовы; обновите очередь.":"Проверка не подтверждена.");
   setBooking("");setDocument("");setReason("");setConfirmed(false);onDone();
  }catch(e){setError(e instanceof Error?e.message:"Проверка не подтверждена.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 return <section aria-label="Проверка полноты наблюдений"><h3>Проверка полноты жалоб и инцидентов</h3><p>Непроверенные консультации: {items.length} (до 50). Отсутствие жалоб не подтверждает безопасность. Проверка не разрешает масштабирование сама по себе.</p>
 <label>Консультация <select value={booking} disabled={busy} onChange={e=>{setBooking(e.target.value);setConfirmed(false);setDocument("");setReason("");setCode("");setError("");}}><option value="">Выберите консультацию</option>{items.map(b=><option key={b.booking_id} value={b.booking_id}>{b.booking_id} · {new Date(b.updated_at).toLocaleString("ru-RU")}</option>)}</select></label>
 <label>Идентификатор проверенного документа <input value={document} onChange={e=>{setDocument(e.target.value);setConfirmed(false);}} maxLength={500} disabled={busy}/></label>
 <label>Основание полноты наблюдений <input value={reason} onChange={e=>{setReason(e.target.value);setConfirmed(false);}} maxLength={500} disabled={busy}/></label>
 <p>Не вводите медицинские данные. Все поступившие обращения должны быть рассмотрены, а отсутствие обращений — подтверждено независимым документированным наблюдением.</p>
 <label><input type="checkbox" checked={confirmed} onChange={e=>setConfirmed(e.target.checked)} disabled={busy}/> Подтверждаю независимую проверку полного комплекта источников</label>
 <label>Одноразовый код <input value={code} onChange={e=>setCode(e.target.value)} maxLength={6} inputMode="numeric" autoComplete="one-time-code" disabled={busy}/></label>
 <button disabled={busy||!valid} onClick={()=>void submit()}>Подтвердить полноту наблюдений</button>{error&&<p role="alert">{error}</p>}</section>;
}

function NoShowReviewPanel({items,onDone}:{items:NoShowReview[];onDone:()=>void}){
 const [selected,setSelected]=useState<NoShowReview|null>(null),[outcome,setOutcome]=useState("UNKNOWN"),[document,setDocument]=useState(""),[reason,setReason]=useState(""),[code,setCode]=useState(""),[confirmed,setConfirmed]=useState(false),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const lock=useRef(false);
 const current=items.find(i=>i.booking_id===selected?.booking_id);
 const item=current&&selected&&current.source_hash===selected.source_hash&&current.booking_state===selected.booking_state&&current.revision===selected.revision?selected:null;
 useEffect(()=>{
  if(selected&&!item&&!busy){
   setSelected(null);setOutcome("UNKNOWN");setDocument("");setReason("");setCode("");setConfirmed(false);
   setError("Сведения о записи изменились. Выберите запись заново и проверьте доказательства.");
  }
 },[selected,item,busy]);
 const valid=!!item&&(item.booking_state!=="CONFIRMED"||["CLIENT","SPECIALIST","BOTH"].includes(outcome))&&confirmed&&document.trim().length>=10&&reason.trim().length>=10&&/^\d{6}$/.test(code);
 async function submit(){
  if(!item||!valid||lock.current)return;
  lock.current=true;setBusy(true);setError("");
  try{
   const r=await fetch("/v1/admin/bookings/"+encodeURIComponent(item.booking_id)+"/no-show-review",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({responsibility:outcome,document_ref:document.trim(),reason:reason.trim(),code,expected_state:item.booking_state,source_hash:item.source_hash,expected_revision:item.revision})});
   if(!r.ok)throw new Error(r.status===409?"Решение или доказательства изменились. Обновите данные.": "Рассмотрение не подтверждено.");
   setSelected(null);setDocument("");setReason("");setConfirmed(false);onDone();
  }catch(e){setError(e instanceof Error?e.message:"Рассмотрение не подтверждено.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 const labels:Record<string,string>={UNKNOWN:"Не установлена",CLIENT:"Клиент",SPECIALIST:"Специалист",BOTH:"Оба участника",PLATFORM:"Технический сбой"};
 return <section aria-label="Ответственность за неявку"><h3>Ответственность за неявку</h3><p>До 100 записей после окончания сеанса. Сначала показаны случаи без решения. Неявка сама по себе не доказывает вину.</p>
 <label>Бронирование <select value={item?.booking_id??""} disabled={busy} onChange={e=>{setSelected(items.find(i=>i.booking_id===e.target.value)??null);setOutcome("UNKNOWN");setDocument("");setReason("");setCode("");setConfirmed(false);setError("");}}><option value="">Выберите</option>{items.map(i=><option key={i.booking_id} value={i.booking_id}>{i.booking_id} · {i.booking_state==="CONFIRMED"?"Проверить явку":labels[i.responsibility]??i.responsibility}</option>)}</select></label>
 {item&&<><p>{item.booking_state==="CONFIRMED"?"Подтверждение переведёт запись в статус «Неявка». Если явка неизвестна или был технический сбой, оставьте запись без изменений.":item.basis} · ревизия {item.revision}</p><details><summary>События и доказательства</summary><pre style={{whiteSpace:"pre-wrap",overflowWrap:"anywhere"}}>{JSON.stringify(item.source_set,null,2)}</pre></details>
 <label>Решение <select value={outcome} disabled={busy} onChange={e=>{setOutcome(e.target.value);setConfirmed(false);}}>{Object.entries(labels).filter(([k])=>item.booking_state==="CONFIRMED"?k!=="PLATFORM":item.basis!=="TECHNICAL_FAILURE_EVIDENCE"||k==="PLATFORM"||k==="UNKNOWN").map(([k,v])=><option key={k} value={k}>{v}</option>)}</select></label>
 <label>Ссылка на проверенное доказательство <input value={document} maxLength={500} disabled={busy} onChange={e=>{setDocument(e.target.value);setConfirmed(false);}}/></label>
 <label>Обоснование <input value={reason} maxLength={500} disabled={busy} onChange={e=>{setReason(e.target.value);setConfirmed(false);}}/></label>
 <label><input type="checkbox" checked={confirmed} disabled={busy} onChange={e=>setConfirmed(e.target.checked)}/> Независимо проверены доказательства; медицинские данные не включены</label>
 <label>Одноразовый код <input value={code} maxLength={6} inputMode="numeric" autoComplete="one-time-code" disabled={busy} onChange={e=>setCode(e.target.value)}/></label>
 <button disabled={!valid||busy} onClick={()=>void submit()}>{item.booking_state==="CONFIRMED"?"Подтвердить неявку":"Зафиксировать решение"}</button></>}{error&&<p role="alert">{error}</p>}</section>;
}
