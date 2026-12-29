"use client";

import {useCallback,useEffect,useRef,useState} from "react";
import {OperationsPanel, RetryOperation} from "./operations";
import {EmailAccount} from "../account/email-account";
import "./admin.css";
import {FinancePanel} from "./finance";
import {moderationQueuePath,readModerationPage} from "../../../../packages/contracts/src/specialist-moderation-page";

type Profile={id:string;identity_id:string;display_name:string;profession_code:string;profile_complete:boolean;review_state:string;evidence:{id:string;kind:string;topic_id:string;reference:string;state:string}[]};

const overviewLabels: Record<string,string> = {
 users:"Пользователи", registered_users:"Подтверждённые email", specialists:"Специалисты", organizations:"Организации",
 future_slots:"Будущие слоты", active_bookings:"Активные записи",
 active_consultations:"Активные консультации", pending_payments:"Незавершённые платежи",
 pending_refunds:"Незавершённые возвраты", pending_deletions:"Запросы на удаление",
 pending_events:"Ожидающие события",
};

const registryLabels: Record<string,string> = {
 users:"Пользователи", specialists:"Специалисты", organizations:"Организации",
 organization_members:"Участники организаций", organization_products:"Продукты организаций", outbox:"Очередь событий", connectors:"Интеграции", notification_deliveries:"Неподтверждённые доставки", directions:"Направления организаций", slots:"Будущие слоты", bookings:"Записи", waitlist:"Лист ожидания", consultations:"Консультации", deletions:"Удаление аккаунтов", payments:"Платежи", refunds:"Возвраты",store_subscriptions:"Подписки магазинов", audit:"Журнал изменений", calendar:"Календарная синхронизация", notifications:"Уведомления и доказательства",
};
const noticeScopes:Record<string,string>={ACADEMY_LEARNING:"Academy: обучение",ACADEMY_ORDER:"Academy: покупки",STORE:"Подписки в магазинах",LIVE_EVENT:"Мероприятия",FINANCE:"Расчёты специалиста",BOOKING_REFUND:"Возвраты консультаций",WAITLIST:"Лист ожидания",BOOKING:"Записи"};
const noticeStates:Record<string,string>={TRANSPORT_NOT_CONFIGURED:"Уведомление зарегистрировано; доставка не подключена",SUPPRESSED_STALE:"Историческая запись; текущее основание утрачено",SUPPRESSED_PREFERENCE:"Историческая запись; согласие на эту категорию отключено",SUPPRESSED_ACCOUNT:"Историческая запись; аккаунт ограничен или выведен из обслуживания",DELIVERY_EVIDENCE_CONFLICT:"Противоречие доказательств доставки; нужна проверка",DELIVERED:"Доставка подтверждена",DELIVERY_RECORDED:"Запись о доставке есть; получение не подтверждено",INTENT_CREATED:"Уведомление зарегистрировано; доставка не подтверждена"};
const validRegistryID=(v:string)=>/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(v);
type RegistryItem={bank_capture_readback?:boolean;live_event_refund?:boolean;scope?:string;resource_id?:string;related_id?:string;availability_checked_at?:string;availability_notified_at?:string;registration_state?:string;email_hint?:string;verified_at?:string;active_sessions?:number;attempts?:number;can_retry?:boolean;retry_queued?:boolean;identity_id?:string;direction_id?:string;cancellation_blocker?:string;can_cancel?:boolean;order_id?:string;payment_attempt_id?:string;booking_id?:string;specialist_identity_id?:string;client_identity_id?:string;slot_id?:string;transfer_candidates?:{id:string;starts_at:string;ends_at:string}[];amount_minor?:number;currency?:string;action?:string;resource_ref?:string;organization_id?:string;organization_name?:string;id:string;name?:string;status:string;roles?:string[];profession?:string;starts_at?:string;ends_at?:string;created_at?:string;updated_at?:string};

function SlotAction({item,onDone,onClose}:{item:RegistryItem;onDone:()=>void;onClose:()=>void}){
 const [action,setAction]=useState("move");
 const [start,setStart]=useState("");
 const [end,setEnd]=useState("");
 const [reason,setReason]=useState("");
 const [code,setCode]=useState("");
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 const lock=useRef(false);
 async function submit(){
  if(lock.current||!/^\d{6}$/.test(code)||reason.trim().length<3)return;
  lock.current=true;setBusy(true);setError("");
  try{
   const body:{action:string;reason:string;code:string;starts_at?:string;ends_at?:string}={action,reason:reason.trim(),code};
   if(action==="move"){
    const a=new Date(start),b=new Date(end);
    if(!Number.isFinite(a.getTime())||!Number.isFinite(b.getTime())||b<=a)throw new Error("Укажите корректные даты.");
    body.starts_at=a.toISOString();body.ends_at=b.toISOString();
   }
   const response=await fetch("/v1/admin/slots/"+encodeURIComponent(item.id)+"/change",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify(body)});
   if(!response.ok)throw new Error(response.status===403?"Нет полномочий или код недействителен.":response.status===409?"Слот уже используется или пересекается с другим.":response.status===503?"Управление расписанием недоступно.":"Изменение не выполнено.");
   onDone();
  }catch(e){setError(e instanceof Error?e.message:"Ошибка операции.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 return <section aria-label="Изменение слота"><h3>Изменение слота {item.id}</h3>
 <label>Действие <select value={action} disabled={busy} onChange={e=>setAction(e.target.value)}><option value="move">Изменить время</option><option value="delete">Удалить свободный слот</option></select></label>
 {action==="move"&&<><label>Начало (местное время) <input type="datetime-local" value={start} onChange={e=>setStart(e.target.value)} disabled={busy}/></label><label>Окончание (местное время) <input type="datetime-local" value={end} onChange={e=>setEnd(e.target.value)} disabled={busy}/></label></>}
 <label>Причина <input value={reason} maxLength={500} disabled={busy} onChange={e=>setReason(e.target.value)}/></label>
 <label>Одноразовый код <input value={code} inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy} onChange={e=>setCode(e.target.value)}/></label>
 {error&&<p role="alert">{error}</p>}
 <button disabled={busy||reason.trim().length<3||!/^\d{6}$/.test(code)||(action==="move"&&(!start||!end))} onClick={()=>void submit()}>{action==="delete"?"Подтвердить удаление":"Подтвердить изменение"}</button>
 <button disabled={busy} onClick={onClose}>Отмена</button></section>;
}

function DirectionAction({item,onDone,onClose,organization=false}:{item:RegistryItem;onDone:()=>void;onClose:()=>void;organization?:boolean}){
 const [reason,setReason]=useState("");
 const [code,setCode]=useState("");
 const [error,setError]=useState("");
 const [busy,setBusy]=useState(false);
 const lock=useRef(false);
 async function submit(){
  if(lock.current||(!organization&&!item.organization_id)||reason.trim().length<3||!/^\d{6}$/.test(code))return;
  lock.current=true;setBusy(true);setError("");
  try{
   const path=organization?"/v1/admin/organizations/"+encodeURIComponent(item.id)+"/archive":"/v1/admin/organizations/"+encodeURIComponent(item.organization_id!)+"/directions/"+encodeURIComponent(item.id)+"/archive";
   const response=await fetch(path,{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({reason:reason.trim(),code})});
   if(!response.ok)throw new Error(response.status===403?"Нет полномочий или код недействителен.":response.status===409?"Объект уже изменён.":"Архивирование не выполнено.");
   onDone();
  }catch(e){setError(e instanceof Error?e.message:"Ошибка операции.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 return <section aria-label={organization?"Архивирование организации":"Архивирование направления"}><h3>Архивировать {item.name||item.id}</h3>
 <p>{organization?"Организация и её направления будут архивированы.":"Направление будет архивировано."} История и существующие обязательства сохранятся.</p>
 <label>Причина <input value={reason} maxLength={500} disabled={busy} onChange={e=>setReason(e.target.value)}/></label>
 <label>Одноразовый код <input value={code} inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy} onChange={e=>setCode(e.target.value)}/></label>
 {error&&<p role="alert">{error}</p>}
 <button disabled={busy||reason.trim().length<3||!/^\d{6}$/.test(code)} onClick={()=>void submit()}>Подтвердить архивирование</button>
 <button disabled={busy} onClick={onClose}>Отмена</button></section>;
}

function AccountAction({item,onDone,onClose,member=false}:{item:RegistryItem;onDone:()=>void;onClose:()=>void;member?:boolean}){
 const restricted=item.status!==(member?"SUSPENDED":"RESTRICTED");
 const [reason,setReason]=useState("");
 const [code,setCode]=useState("");
 const [error,setError]=useState("");
 const [busy,setBusy]=useState(false);
 const lock=useRef(false);
 async function submit(){
  if(lock.current||reason.trim().length<3||!/^\d{6}$/.test(code))return;
  lock.current=true;setBusy(true);setError("");
  try{
   const path=member?"/v1/admin/organizations/"+encodeURIComponent(item.organization_id!)+"/members/"+encodeURIComponent(item.identity_id!)+"/restriction":"/v1/admin/users/"+encodeURIComponent(item.id)+"/restriction";
   const response=await fetch(path,{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({restricted,reason:reason.trim(),code})});
   if(!response.ok)throw new Error(response.status===403?"Нет полномочий или код недействителен.":response.status===409?"Статус уже изменился.":"Операция не выполнена.");
   onDone();
  }catch(e){setError(e instanceof Error?e.message:"Ошибка операции.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 return <section aria-label="Управление доступом"><h3>{restricted?"Ограничить доступ":"Восстановить доступ"}: {item.id}</h3>
 <p>Операция не удаляет данные и не отменяет финансовые обязательства.</p>
 <label>Причина <input value={reason} maxLength={500} disabled={busy} onChange={e=>setReason(e.target.value)}/></label>
 <label>Одноразовый код <input value={code} inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy} onChange={e=>setCode(e.target.value)}/></label>
 {error&&<p role="alert">{error}</p>}
 <button disabled={busy||reason.trim().length<3||!/^\d{6}$/.test(code)} onClick={()=>void submit()}>Подтвердить</button>
 <button disabled={busy} onClick={onClose}>Отмена</button></section>;
}

const cancellationBlockers:Record<string,string>={NOT_FUTURE_LIVE_BOOKING:"Запись не относится к будущим консультациям",CONSULTATION_ACTIVE:"Консультация уже активна или выдан доступ",CALENDAR_UNSETTLED:"Календарь ожидает подтверждения провайдера",PAYMENT_REVIEW:"Требуется проверка платежа",REFUND_UNAVAILABLE:"Нет подтверждённого основания для полного банковского возврата"};
function BookingCancel({item,onDone,onClose}:{item:RegistryItem;onDone:()=>void;onClose:()=>void}){
 const [reason,setReason]=useState("");
 const [code,setCode]=useState("");
 const [error,setError]=useState("");
 const [busy,setBusy]=useState(false);
 const lock=useRef(false);
 async function submit(){
  if(lock.current||reason.trim().length<3||!/^\d{6}$/.test(code))return;
  lock.current=true;setBusy(true);setError("");
  try{
   const response=await fetch("/v1/admin/bookings/"+encodeURIComponent(item.id)+"/cancel",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({reason:reason.trim(),code})});
   if(!response.ok)throw new Error(response.status===403?"Нет полномочий или код недействителен.":response.status===409?"Отмена невозможна: проверьте состояние записи и платежа.":"Отмена не выполнена.");
   onDone();
  }catch(e){setError(e instanceof Error?e.message:"Ошибка операции.");}
  finally{setCode("");setBusy(false);lock.current=false;}
 }
 return <section aria-label="Отмена консультации"><h3>Отменить запись {item.id}</h3>
 <p>Для оплаченной записи будет создан запрос на возврат. Возврат не считается выполненным до подтверждения провайдера.</p>
 <label>Причина <input value={reason} maxLength={500} disabled={busy} onChange={e=>setReason(e.target.value)}/></label>
 <label>Одноразовый код <input value={code} inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy} onChange={e=>setCode(e.target.value)}/></label>
 {error&&<p role="alert">{error}</p>}
 <button disabled={busy||reason.trim().length<3||!/^\d{6}$/.test(code)} onClick={()=>void submit()}>Подтвердить отмену консультации</button>
 <button disabled={busy} onClick={onClose}>Назад</button></section>;
}

function BookingReschedule({item,onDone,onClose}:{item:RegistryItem;onDone:()=>void;onClose:()=>void}){
 const [target,setTarget]=useState("");
 const [reason,setReason]=useState("");
 const [code,setCode]=useState("");
 const [busy,setBusy]=useState(false);
 const [error,setError]=useState("");
 const lock=useRef(false);
 const operation=useRef<{fingerprint:string;id:string}|null>(null);
 const valid=Boolean(item.slot_id&&item.transfer_candidates?.some(slot=>slot.id===target)&&reason.trim().length>=3&&/^\d{6}$/.test(code));
 async function submit(){
  if(lock.current||!valid)return;
  lock.current=true;setBusy(true);setError("");
  try{
   const fingerprint=JSON.stringify([item.id,item.slot_id,target,reason.trim()]);
   if(operation.current?.fingerprint!==fingerprint)operation.current={fingerprint,id:crypto.randomUUID()};
   const response=await fetch("/v1/admin/bookings/"+encodeURIComponent(item.id)+"/reschedule",{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1","Idempotency-Key":operation.current.id},body:JSON.stringify({source_slot_id:item.slot_id,target_slot_id:target,reason:reason.trim(),code})});
   if(!response.ok)throw new Error(response.status===403?"Нет полномочий или код недействителен.":response.status===409?"Запись или слот изменились. Обновите реестр.":"Перенос не выполнен. Проверьте актуальное состояние записи.");
   onDone();
  }catch(e){setError(e instanceof Error?e.message:"Ошибка переноса. Повторите тот же запрос для проверки результата.");}
  finally{setBusy(false);lock.current=false;}
 }
 return <section aria-label="Перенос консультации"><h3>Перенос консультации</h3>
 <p>Текущее время: {item.starts_at&&new Date(item.starts_at).toLocaleString("ru-RU")}. Специалист, услуга и оплата сохраняются.</p>
 <label>Новое время <select value={target} disabled={busy} onChange={e=>setTarget(e.target.value)}><option value="">Выберите слот</option>{item.transfer_candidates?.map(slot=><option key={slot.id} value={slot.id}>{new Date(slot.starts_at).toLocaleString("ru-RU")} — {new Date(slot.ends_at).toLocaleTimeString("ru-RU")}</option>)}</select></label>
 <label>Причина <input value={reason} maxLength={500} disabled={busy} onChange={e=>setReason(e.target.value)}/></label>
 <label>Одноразовый код <input value={code} inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy} onChange={e=>setCode(e.target.value)}/></label>
 {error&&<p role="alert">{error}</p>}
 <button disabled={busy||!valid} onClick={()=>void submit()}>Подтвердить перенос</button>
 <button disabled={busy} onClick={onClose}>Отмена</button></section>;
}

function PlatformRegistry({initialKind="users",adminIdentity=""}:{initialKind?:string;adminIdentity?:string}){
 const [selectedRetry,setSelectedRetry]=useState<RegistryItem|null>(null);
 const [selectedTransfer,setSelectedTransfer]=useState<RegistryItem|null>(null);
 const [kind,setKind]=useState(initialKind);
 const [filter,setFilter]=useState<{field:string;value:string}|null>(null);
 const [history,setHistory]=useState<{kind:string;filter:{field:string;value:string}|null}[]>([]);
 const [lookup,setLookup]=useState("");
 const [lookupField,setLookupField]=useState("id");

 const [selectedSlot,setSelectedSlot]=useState<RegistryItem|null>(null);
 const [selectedBooking,setSelectedBooking]=useState<RegistryItem|null>(null);
 const [selectedAccount,setSelectedAccount]=useState<RegistryItem|null>(null);
 const [selectedDirection,setSelectedDirection]=useState<RegistryItem|null>(null);
 const [operationNotice,setOperationNotice]=useState("");
 const [cursor,setCursor]=useState("");
 const [revision,setRevision]=useState(0);
 const [data,setData]=useState<{items:RegistryItem[];next_cursor:string}|null>(null);
 const [status,setStatus]=useState("Загрузка…");
 const actionOpen=Boolean(selectedRetry||selectedTransfer||selectedSlot||selectedBooking||selectedAccount||selectedDirection);
 function navigate(next:string,field="",value=""){
  if(actionOpen)return;
  setHistory(h=>[...h,{kind,filter}]);setKind(next);setFilter(field?{field,value}:null);setCursor("");setData(null);setOperationNotice("");setLookup("");setLookupField("id");
 }
 function back(){
  const previous=history[history.length-1];if(!previous||actionOpen)return;
  setHistory(h=>h.slice(0,-1));setKind(previous.kind);setFilter(previous.filter);setCursor("");setData(null);setLookup("");setOperationNotice("");
 }
 useEffect(()=>{
  const controller=new AbortController();
  setData(null);setStatus("Загрузка…");
  async function load(){
   try{
    if(kind==="notifications"&&!validRegistryID(adminIdentity))throw new Error("Не удалось подтвердить текущего администратора. Проверьте доступ.");
    const response=await fetch("/v1/admin/records/"+encodeURIComponent(kind)+"?"+new URLSearchParams({after:cursor,...(filter||{})}).toString(),{credentials:"include",cache:"no-store",signal:controller.signal,headers:kind==="notifications"?{"X-APGIC-Admin-Identity":adminIdentity}:{} });
    if(!response.ok)throw new Error(response.status===401?"Войдите в систему.":response.status===403?"Нет полномочий администратора платформы.":"Реестр недоступен.");
    const result=await response.json() as {items:RegistryItem[];next_cursor:string};
    if(kind==="notifications"&&response.headers.get("X-APGIC-Admin-Identity")!==adminIdentity)throw new Error("Сессия администратора изменена.");
    if(!controller.signal.aborted){setData(result);setStatus("");}
   }catch(error){if(!controller.signal.aborted){setData(null);setStatus(error instanceof Error?error.message:"Ошибка загрузки.");}}
  }
  void load();
  const refresh=()=>{if(kind==="notifications"&&document.visibilityState==="visible"){setData(null);setRevision(n=>n+1);}};
  const timer=kind==="notifications"?setInterval(refresh,15000):undefined;
  window.addEventListener("focus",refresh);
  return ()=>{controller.abort();window.removeEventListener("focus",refresh);if(timer!==undefined)clearInterval(timer);};
 },[kind,cursor,revision,filter,adminIdentity]);
 return <section aria-label="Реестры платформы"><h2>Реестры платформы</h2>
 <label>Раздел <select value={kind} disabled={actionOpen} onChange={event=>navigate(event.target.value)}>{Object.entries(registryLabels).map(([key,label])=><option key={key} value={key}>{label}</option>)}</select></label>
 <button disabled={actionOpen} onClick={()=>{setData(null);setCursor("");setRevision(n=>n+1);}}>Обновить</button>
 <button disabled={actionOpen||history.length===0} onClick={back}>Назад по связям</button>
 {filter&&<p>Фильтр: {filter.field} · <code>{filter.value}</code> <button disabled={actionOpen} onClick={()=>navigate(kind)}>Все записи</button></p>}
 {kind==="notifications"&&<>
  <p>Реестр показывает сохранённое основание и состояние доставки. История не разрешает повторную отправку; сведения об оплате и доступе подтверждаются своими сервисами.</p>
  <label>Контур уведомлений <select value={filter?.field==="scope"?filter.value:""} onChange={e=>e.target.value?navigate(kind,"scope",e.target.value):navigate(kind)}><option value="">Все контуры</option>{Object.entries(noticeScopes).map(([v,label])=><option key={v} value={v}>{label}</option>)}</select></label>
 </>}
 <form onSubmit={e=>{e.preventDefault();if(validRegistryID(lookup.trim()))navigate(kind,kind==="notifications"?lookupField:"id",lookup.trim());}}>
 {kind==="notifications"&&<label>Вид идентификатора <select value={lookupField} onChange={e=>setLookupField(e.target.value)}><option value="id">Запись уведомления</option><option value="resource_id">Основной объект</option><option value="related_id">Связанный объект</option><option value="booking_id">Запись консультации</option><option value="order_id">Заказ Academy</option></select></label>}
 <label>Найти запись по ID <input value={lookup} onChange={e=>setLookup(e.target.value)} disabled={actionOpen}/></label>
 <button disabled={actionOpen||!validRegistryID(lookup.trim())}>Найти</button></form>
 {operationNotice&&<p role="status">{operationNotice}</p>}
 {selectedRetry&&<RetryOperation kind={kind} id={selectedRetry.id} onClose={()=>setSelectedRetry(null)} onDone={()=>{setSelectedRetry(null);setOperationNotice("Приоритет повтора сохранён. Исполнение и результат подтверждает штатный обработчик.");setData(null);setCursor("");setRevision(n=>n+1);}}/>}
 {selectedTransfer&&<BookingReschedule key={selectedTransfer.id} item={selectedTransfer} onClose={()=>setSelectedTransfer(null)} onDone={()=>{setSelectedTransfer(null);setOperationNotice("Консультация перенесена. Уведомления поставлены в очередь. Состояние календаря доступно в реестре синхронизации.");setData(null);setCursor("");setRevision(n=>n+1);}}/>}
 {selectedBooking&&<BookingCancel key={selectedBooking.id} item={selectedBooking} onClose={()=>setSelectedBooking(null)} onDone={()=>{setSelectedBooking(null);setOperationNotice("Запись отменена. Статус возврата проверяйте в реестре возвратов.");setData(null);setCursor("");setRevision(n=>n+1);}}/>}
 {selectedAccount&&<AccountAction member={kind==="organization_members"} key={selectedAccount.id} item={selectedAccount} onClose={()=>setSelectedAccount(null)} onDone={()=>{setSelectedAccount(null);setOperationNotice("Доступ изменён.");setData(null);setCursor("");setRevision(n=>n+1);}}/>}
 {selectedDirection&&<DirectionAction organization={kind==="organizations"} key={selectedDirection.id} item={selectedDirection} onClose={()=>setSelectedDirection(null)} onDone={()=>{setSelectedDirection(null);setOperationNotice(kind==="organizations"?"Организация архивирована.":"Направление архивировано.");setData(null);setCursor("");setRevision(n=>n+1);}}/>}
 {selectedSlot&&<SlotAction key={selectedSlot.id} item={selectedSlot} onClose={()=>setSelectedSlot(null)} onDone={()=>{setSelectedSlot(null);setOperationNotice("Расписание изменено.");setData(null);setCursor("");setRevision(n=>n+1);}}/>}
 {status&&<p role="status">{status}</p>}
 {data&&<>{data.items.length===0?<p>Нет записей.</p>:<div style={{overflowX:"auto"}}><table><thead><tr><th>Идентификатор / название</th><th>Статус</th><th>Сведения</th></tr></thead><tbody>
 {data.items.map(item=><tr key={item.id}><td>{item.name&&<strong>{item.name} </strong>}<code>{item.id}</code></td><td>{kind==="notifications"?noticeStates[item.status]??"Статус не подтверждён":item.status}</td><td>{[kind==="notifications"&&item.scope?noticeScopes[item.scope]:null,item.action,item.resource_ref,item.related_id&&"Связанный объект: "+item.related_id,item.availability_checked_at&&`Проверено: ${new Date(item.availability_checked_at).toLocaleString("ru-RU")}`,item.availability_notified_at&&`Сигнал в кабинете: ${new Date(item.availability_notified_at).toLocaleString("ru-RU")}`,typeof item.amount_minor==="number"&&item.currency?new Intl.NumberFormat("ru-RU",{style:"currency",currency:item.currency}).format(item.amount_minor/100):null,item.organization_name,item.specialist_identity_id&&`Специалист: ${item.specialist_identity_id}`,item.client_identity_id&&`Клиент: ${item.client_identity_id}`,item.registration_state==="VERIFIED_EMAIL"?"Email подтверждён":item.registration_state==="LEGACY"?"Без email":null,item.email_hint,typeof item.active_sessions==="number"?`Активные сессии: ${item.active_sessions}`:null,item.roles?.join(", "),item.profession,item.starts_at&&new Date(item.starts_at).toLocaleString("ru-RU"),item.ends_at&&new Date(item.ends_at).toLocaleString("ru-RU"),item.created_at&&new Date(item.created_at).toLocaleString("ru-RU"),item.updated_at&&new Date(item.updated_at).toLocaleString("ru-RU")].filter(Boolean).join(" · ")}
 {typeof item.attempts==="number"&&<p>Попыток: {item.attempts}</p>}{item.retry_queued&&<p>Приоритет повтора установлен</p>}{(kind==="outbox"||kind==="calendar")&&item.can_retry&&<button disabled={actionOpen} onClick={()=>setSelectedRetry(item)}>Приоритетный повтор</button>}
 <div aria-label="Связанные записи">
 {kind==="notifications"&&item.resource_id&&<button disabled={actionOpen} onClick={()=>navigate(kind,"resource_id",item.resource_id!)}>Уведомления объекта</button>}
 {kind==="notifications"&&item.related_id&&<button disabled={actionOpen} onClick={()=>navigate(kind,"related_id",item.related_id!)}>Уведомления связанного объекта</button>}
 {item.specialist_identity_id&&<>{["payments","refunds"].map(section=><button key={section} disabled={actionOpen} onClick={()=>navigate(section,"specialist_identity_id",item.specialist_identity_id!)}>{registryLabels[section]} по записям специалиста</button>)}<button disabled={actionOpen} onClick={()=>navigate("users","id",item.specialist_identity_id!)}>Аккаунт специалиста</button><button disabled={actionOpen} onClick={()=>navigate("specialists","specialist_identity_id",item.specialist_identity_id!)}>Профиль специалиста</button><button disabled={actionOpen} onClick={()=>navigate("slots","specialist_identity_id",item.specialist_identity_id!)}>Расписание специалиста</button><button disabled={actionOpen} onClick={()=>navigate("bookings","specialist_identity_id",item.specialist_identity_id!)}>Записи специалиста</button></>}
 {item.client_identity_id&&<button disabled={actionOpen} onClick={()=>navigate("users","id",item.client_identity_id!)}>Аккаунт клиента</button>}
 {kind==="users"&&<>{["payments","refunds"].map(section=><button key={section} disabled={actionOpen} onClick={()=>navigate(section,"client_identity_id",item.id)}>{registryLabels[section]} клиента</button>)}<button disabled={actionOpen} onClick={()=>navigate("bookings","client_identity_id",item.id)}>Записи клиента</button><button disabled={actionOpen} onClick={()=>navigate("specialists","specialist_identity_id",item.id)}>Профиль специалиста</button></>}
 {kind==="slots"&&<button disabled={actionOpen} onClick={()=>navigate("bookings","slot_id",item.id)}>Записи слота</button>}
 {item.slot_id&&<button disabled={actionOpen} onClick={()=>navigate("slots","id",item.slot_id!)}>Слот</button>}
 {item.payment_attempt_id&&<button disabled={actionOpen} onClick={()=>navigate("payments","id",item.payment_attempt_id!)}>Исходный платёж</button>}
 {kind==="payments"&&item.bank_capture_readback===true&&validRegistryID(item.id)&&<a href={"/finance/operations#capture-attempt="+encodeURIComponent(item.id)}>Диагностика банковской попытки (MFA)</a>}
 {kind==="store_subscriptions"&&validRegistryID(item.id)&&<a href={"/finance/operations#store-subscription="+encodeURIComponent(item.id)}>Диагностика подписки (MFA)</a>}
 {kind==="refunds"&&item.live_event_refund===true&&validRegistryID(item.id)&&<a href={"/finance/operations#live-refund="+encodeURIComponent(item.id)}>Проверить возврат мероприятия (MFA)</a>}
 {kind==="payments"&&<button disabled={actionOpen} onClick={()=>navigate("refunds","payment_attempt_id",item.id)}>Возвраты платежа</button>}
 {item.order_id&&<><button disabled={actionOpen} onClick={()=>navigate("payments","order_id",item.order_id!)}>Платежи заказа</button><button disabled={actionOpen} onClick={()=>navigate("refunds","order_id",item.order_id!)}>Возвраты заказа</button></>}
 {item.booking_id&&<button disabled={actionOpen} onClick={()=>navigate("bookings","id",item.booking_id!)}>Запись</button>}
 {kind==="bookings"&&<>{["consultations","calendar","notifications","payments","refunds","waitlist"].map(section=><button key={section} disabled={actionOpen} onClick={()=>navigate(section,"booking_id",item.id)}>{registryLabels[section]}</button>)}</>}
 {kind==="organizations"&&<>{["directions","organization_members","organization_products"].map(section=><button key={section} disabled={actionOpen} onClick={()=>navigate(section,"organization_id",item.id)}>{registryLabels[section]}</button>)}</>}
 {item.identity_id&&<button disabled={actionOpen} onClick={()=>navigate("users","id",item.identity_id!)}>Аккаунт участника</button>}
 {item.direction_id&&<button disabled={actionOpen} onClick={()=>navigate("directions","id",item.direction_id!)}>Направление продукта</button>}
 {item.organization_id&&<button disabled={actionOpen} onClick={()=>navigate("organizations","id",item.organization_id!)}>Организация</button>}
 </div>{kind==="bookings"&&item.status==="CONFIRMED"&&item.starts_at&&new Date(item.starts_at).getTime()>Date.now()&&<button disabled={actionOpen||!item.transfer_candidates?.length||!item.slot_id} onClick={()=>{setOperationNotice("");setSelectedTransfer(item);}}>Перенести консультацию ({item.transfer_candidates?.length??0})</button>}{kind==="bookings"&&["HELD","PENDING_PAYMENT","CONFIRMED"].includes(item.status)&&item.starts_at&&new Date(item.starts_at).getTime()>Date.now()&&<button disabled={actionOpen||item.can_cancel!==true} title={item.can_cancel===true?"":cancellationBlockers[item.cancellation_blocker??""]??"Отмена недоступна"} onClick={()=>{setOperationNotice("");setSelectedBooking(item);}}>Отменить запись</button>}{kind==="bookings"&&item.can_cancel!==true&&item.cancellation_blocker&&<p role="status">{cancellationBlockers[item.cancellation_blocker]??"Отмена недоступна"}</p>}{(kind==="users"||(kind==="organization_members"&&item.action==="MEMBER"&&["ACTIVE","SUSPENDED"].includes(item.status)))&&<button disabled={actionOpen} onClick={()=>{setOperationNotice("");setSelectedAccount(item);}}>{["RESTRICTED","SUSPENDED"].includes(item.status)?"Восстановить доступ":"Ограничить доступ"}</button>}{(kind==="directions"||kind==="organizations")&&item.status==="ACTIVE"&&<button disabled={actionOpen} onClick={()=>{setOperationNotice("");setSelectedDirection(item);}}>Архивировать</button>}{kind==="slots"&&item.status==="UNBOOKED"&&<button disabled={actionOpen} onClick={()=>{setOperationNotice("");setSelectedSlot(item);}}>Изменить слот</button>}</td></tr>)}
 </tbody></table></div>}
 {cursor&&<button disabled={actionOpen} onClick={()=>{setData(null);setCursor("");}}>Первая страница</button>}
 {data.next_cursor&&<button disabled={actionOpen} onClick={()=>{setCursor(data.next_cursor);setData(null);}}>Следующая страница</button>}</>}
 </section>;
}

function PlatformOverview(){
 const [data,setData]=useState<Record<string,number>|null>(null);
 const [status,setStatus]=useState("Загрузка сводки…");
 const load=useCallback(async(signal:AbortSignal)=>{
  try{
   const response=await fetch("/v1/admin/overview",{credentials:"include",cache:"no-store",signal});
   if(!response.ok)throw new Error(response.status===401?"Войдите в систему.":response.status===403?"Нет полномочий администратора платформы.":"Сводка недоступна.");
   const result=await response.json() as Record<string,number>;
   if(!signal.aborted){setData(result);setStatus("");}
  }catch(error){if(!signal.aborted){setData(null);setStatus(error instanceof Error?error.message:"Ошибка загрузки.");}}
 },[]);
 const [revision,setRevision]=useState(0);
 useEffect(()=>{const controller=new AbortController();void load(controller.signal);return ()=>controller.abort();},[load,revision]);
 return <section aria-label="Сводка платформы"><h2>Состояние платформы</h2>
 <button onClick={()=>setRevision(n=>n+1)}>Обновить сводку</button>
 {status&&<p role="status">{status}</p>}
 {data&&<dl style={{display:"grid",gridTemplateColumns:"repeat(auto-fit,minmax(180px,1fr))",gap:"16px"}}>
 {Object.entries(overviewLabels).map(([key,label])=><div key={key}><dt>{label}</dt><dd style={{fontSize:"1.6rem",margin:0}}>{typeof data[key]==="number"?data[key]:"—"}</dd></div>)}
 </dl>}
 </section>;
}

function ModerationPanel({adminIdentity}:{adminIdentity:string}){
 const [profiles,setProfiles]=useState<Profile[]>([]);
 const [status,setStatus]=useState("Загрузка…");
 const [code,setCode]=useState("");
 const [busy,setBusy]=useState(false);
 const [notice,setNotice]=useState("");
 const [selected,setSelected]=useState<{kind:string;id:string;approved:boolean;label:string}|null>(null);
 const locked=useRef(false);
 const [next,setNext]=useState<string|undefined>();
 const generation=useRef(0);const readController=useRef<AbortController|null>(null);
 const load=useCallback(async(after?:string)=>{
  readController.current?.abort();const controller=new AbortController();readController.current=controller;
  const epoch=++generation.current,current=()=>epoch===generation.current&&!controller.signal.aborted;
  setProfiles([]);setNext(undefined);setCode("");setSelected(null);setStatus("Загрузка…");
  try{
   const response=await fetch(moderationQueuePath(after),{credentials:"include",cache:"no-store",signal:controller.signal});
   if(!response.ok)throw new Error(response.status===401?"Войдите в систему.":response.status===403?"Нет полномочий модератора.":response.status===409?"Очередь изменилась. Обновите список.":"Очередь недоступна.");
   if(!adminIdentity||response.headers.get("X-APGIC-Admin-Identity")!==adminIdentity)throw new Error("Сессия модератора изменилась. Проверьте доступ.");
   const data=readModerationPage(await response.json(),after);
   if(current()){setProfiles(data.profiles);setNext(data.next_cursor);setStatus("");}
  }catch(error){if(current()){setProfiles([]);setNext(undefined);setStatus(error instanceof Error?error.message:"Ошибка загрузки.");}}
  finally{if(current())readController.current=null;}
 },[adminIdentity]);
 useEffect(()=>{void load();return()=>{generation.current++;readController.current?.abort();readController.current=null;}},[load]);
 async function decide(kind:string,id:string,approved:boolean){
  if(locked.current||!/^\d{6}$/.test(code))return;
  if(!selected||selected.kind!==kind||selected.id!==id||selected.approved!==approved)return;
  locked.current=true;const epoch=generation.current;setBusy(true);setNotice("");
  try{
   const response=await fetch(`/v1/admin/specialists/${kind}/${encodeURIComponent(id)}/decision`,{method:"POST",credentials:"include",headers:{"Content-Type":"application/json","X-APGIC-Moderation":"decision-v1"},body:JSON.stringify({approved,code})});
   if(epoch!==generation.current)return;
   if(response.status===401||response.status===403){setProfiles([]);setNext(undefined);setStatus("Доступ к очереди не подтверждён. Обновите список.");throw new Error("Нет полномочий или код недействителен.");}
   if(!response.ok)throw new Error("Не удалось применить решение.");
   setNotice("Решение сохранено.");await load();
  }catch(error){setNotice(error instanceof Error?error.message:"Ошибка решения.");}
  finally{setCode("");setSelected(null);setBusy(false);locked.current=false;}
 }
 const disabled=busy||!/^\d{6}$/.test(code);
 function select(kind:string,id:string,approved:boolean,label:string){if(!busy){setCode("");setNotice("");setSelected({kind,id,approved,label});}}
 return <section aria-label="Очередь модерации специалистов"><h2>Очередь модерации специалистов</h2>
 {status?<><p role="status">{status}</p><button disabled={busy||status==="Загрузка…"} onClick={()=>void load()}>Обновить</button></>:<><button disabled={busy} onClick={()=>void load()}>Обновить</button>{next&&<button disabled={busy} onClick={()=>void load(next)}>Следующая страница очереди</button>}
 {selected&&<section aria-label="Подтверждение решения"><h3>{selected.approved?"Одобрение":"Отклонение"}: {selected.label}</h3>
 <label>Одноразовый код модератора <input value={code} onChange={e=>setCode(e.target.value)} inputMode="numeric" autoComplete="one-time-code" maxLength={6} disabled={busy}/></label>
 <button disabled={disabled} onClick={()=>void decide(selected.kind,selected.id,selected.approved)}>Подтвердить решение</button>
 <button disabled={busy} onClick={()=>{setSelected(null);setCode("");}}>Отмена</button></section>}
 {notice&&<p role="status">{notice}</p>}
 {profiles.length===0?<p>Нет заявок на проверку.</p>:profiles.map(p=><article key={p.id}><h3>{p.display_name}</h3><p>{p.profession_code} · {p.review_state}</p>
 {["PENDING","MANUAL_REVIEW"].includes(p.review_state)&&<><button disabled={busy||!p.profile_complete} onClick={()=>select("profile",p.identity_id,true,p.display_name)}>Одобрить профиль</button><button disabled={busy} onClick={()=>select("profile",p.identity_id,false,p.display_name)}>Отклонить профиль</button></>}
 <ul>{p.evidence.map(e=><li key={e.id}>{e.kind} · {e.topic_id} · {e.state} · {e.reference.startsWith("private-document:")?<a href={`/v1/admin/specialists/evidence/${encodeURIComponent(e.id)}/document`}>Скачать документ для проверки</a>:e.reference}{e.state==="SUBMITTED"&&<><button disabled={busy} onClick={()=>select("evidence",e.id,true,p.display_name+" · "+e.reference)}>Одобрить документ</button><button disabled={busy} onClick={()=>select("evidence",e.id,false,p.display_name+" · "+e.reference)}>Отклонить документ</button></>}</li>)}</ul></article>)}</>}
 </section>;
}

type Access="loading"|"owner"|"moderator"|"denied"|"signin"|"error";
const sections=[{id:"overview",label:"Обзор",icon:"◈"},{id:"operations",label:"Мониторинг",icon:"◉"},{id:"users",label:"Пользователи",icon:"◎"},{id:"specialists",label:"Специалисты",icon:"◇"},{id:"organizations",label:"Организации",icon:"▦"},{id:"bookings",label:"Записи",icon:"▣"},{id:"waitlist",label:"Лист ожидания",icon:"◷"},{id:"payments",label:"Финансы",icon:"₽"},{id:"notifications",label:"Уведомления",icon:"◌"},{id:"moderation",label:"Модерация",icon:"✓"},{id:"audit",label:"Журнал",icon:"≡"}];
export default function AdminPage(){
 const [access,setAccess]=useState<Access>("loading");
 const [adminIdentity,setAdminIdentity]=useState("");
 const [section,setSection]=useState("overview");
 const [revision,setRevision]=useState(0);
 useEffect(()=>{
  const controller=new AbortController();
  let checking=false;
  async function check(){
   if(checking||controller.signal.aborted)return;
   checking=true;
   try{
    const options={credentials:"include" as const,cache:"no-store" as const,signal:controller.signal};
    const owner=await fetch("/v1/admin/overview",options);
    if(controller.signal.aborted)return;
    if(owner.ok){setAdminIdentity(owner.headers.get("X-APGIC-Admin-Identity")??"");setAccess("owner");return;}
    if(owner.status!==401&&owner.status!==403){setAdminIdentity("");setAccess("error");return;}
    const moderator=await fetch("/v1/admin/specialists/pending",options);
    if(controller.signal.aborted)return;
    if(moderator.ok){const identity=moderator.headers.get("X-APGIC-Admin-Identity");if(!identity){setAdminIdentity("");setAccess("error");return;}setAdminIdentity(identity);setAccess("moderator");setSection("moderation");return;}
    setAdminIdentity("");setAccess(moderator.status===401?"signin":moderator.status===403?"denied":"error");
   }catch{if(!controller.signal.aborted)setAccess("error");}
   finally{checking=false;}
  }
  void check();
  const focus=()=>void check();
  const timer=setInterval(()=>{if(document.visibilityState==="visible")void check();},30000);
  const invalidate=()=>{controller.abort();setAccess("loading");setAdminIdentity("");setRevision(n=>n+1);};
  const hide=()=>{controller.abort();setAccess("loading");setAdminIdentity("");};
  const visibility=()=>{if(document.visibilityState==="visible")invalidate();else hide();};
  window.addEventListener("focus",focus);window.addEventListener("apgic:client-session-established",invalidate);window.addEventListener("pagehide",hide);window.addEventListener("pageshow",invalidate);document.addEventListener("visibilitychange",visibility);
  return()=>{controller.abort();clearInterval(timer);window.removeEventListener("focus",focus);window.removeEventListener("apgic:client-session-established",invalidate);window.removeEventListener("pagehide",hide);window.removeEventListener("pageshow",invalidate);document.removeEventListener("visibilitychange",visibility);};
 },[revision]);
 if(access!=="owner"&&access!=="moderator")return <main className="apgic-admin-login"><div className="admin-login-card"><a className="admin-brand" href="/">APGIC <small>CONTROL CENTER</small></a><h1>Администрирование APGIC</h1>
 {access==="loading"?<p role="status">Проверяем полномочия…</p>:access==="error"?<><p role="alert">Сервис проверки доступа недоступен.</p><button onClick={()=>setRevision(n=>n+1)}>Повторить проверку</button></>:<><p role="status">{access==="denied"?"Нет полномочий администратора платформы или модератора. Войдите в аккаунт с назначенными полномочиями.":"Войдите в защищённый кабинет."}</p><EmailAccount loginDestination="/admin"/><a href="/account">Регистрация и восстановление доступа</a></>}
 </div></main>;
 const visible=access==="moderator"?sections.filter(x=>x.id==="moderation"):sections;
 return <main className="apgic-admin"><aside className="admin-sidebar"><a className="admin-brand" href="/">APGIC <small>CONTROL CENTER</small></a><p className="admin-role">{access==="owner"?"Администратор платформы":"Модератор"}</p><nav aria-label="Разделы управления">{visible.map(x=><button key={x.id} type="button" aria-current={section===x.id?"page":undefined} onClick={()=>setSection(x.id)}><span aria-hidden="true">{x.icon}</span>{x.label}</button>)}</nav><a href="/account">Учётная запись и выход</a><a href="/">На сайт</a></aside><div className="admin-workspace"><header className="admin-topbar"><div><p>Панель управления</p><h1>Администрирование APGIC</h1></div><button onClick={()=>{setAccess("loading");setRevision(n=>n+1)}}>Проверить доступ</button></header><div className="admin-content" key={section+"|"+adminIdentity}>{access==="moderator"||section==="moderation"?<ModerationPanel adminIdentity={adminIdentity}/>:section==="overview"?<PlatformOverview/>:section==="operations"?<><OperationsPanel/><PlatformRegistry initialKind="outbox" adminIdentity={adminIdentity}/></>:section==="payments"?<><FinancePanel/><PlatformRegistry initialKind="payments" adminIdentity={adminIdentity}/></>:<PlatformRegistry initialKind={section} adminIdentity={adminIdentity}/>}</div></div></main>;
}
