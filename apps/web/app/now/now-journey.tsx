"use client";
import {useEffect,useRef,useState} from "react";
import {createInstantOperationScope,instantSessionLost,InstantAPIError,instantUUID,instantActive,instantBookingLive,requireInstantCurrent,getInstantRequestKey,createInstantDispatch,loadInstantClientView,prepareInstantCanonicalBooking,cancelInstantDispatch,type InstantClientView} from "../../../../packages/contracts/src/instant-journey";
type Intent={id:string;client_identity_id?:string;topics:string[];goals:string[];context:Record<string,string>};
const styles={panel:{background:"var(--apgic-color-surface, #fff)",border:"1px solid var(--apgic-color-line, #dce5f4)",borderRadius:18,padding:22,marginTop:16} as const,button:{padding:"0.7rem 1.1rem",minHeight:46,borderRadius:11,marginTop:14,cursor:"pointer",background:"var(--apgic-color-primary, #1763ed)",color:"#fff",border:"none"} as const};

async function intentAPI(path:string,body:unknown,current:()=>boolean):Promise<Intent>{
 requireInstantCurrent(current);const response=await fetch("/v1"+path,{method:"POST",credentials:"same-origin",cache:"no-store",headers:{"Content-Type":"application/json"},body:JSON.stringify(body)});
 requireInstantCurrent(current);const result=await response.json();requireInstantCurrent(current);
 if(!response.ok)throw new InstantAPIError(response.status,result.code||"INTENT_UNAVAILABLE",result.message_safe||"Не удалось выполнить запрос");
 if(!instantUUID(result.id)||!instantUUID(result.client_identity_id)||(result.topics!=null&&(!Array.isArray(result.topics)||!result.topics.every((x:unknown)=>typeof x==="string")))||(result.goals!=null&&(!Array.isArray(result.goals)||!result.goals.every((x:unknown)=>typeof x==="string")))||(result.context!=null&&(typeof result.context!=="object"||Array.isArray(result.context))))throw Error("Запрос не подтверждён сервером.");
 return {...result,topics:result.topics??[],goals:result.goals??[],context:result.context??{}};
}
export function NowJourney(){
 const [text,setText]=useState(""),[intent,setIntent]=useState<Intent|null>(null),[topic,setTopic]=useState(""),[confirmed,setConfirmed]=useState(false);
 const [view,setView]=useState<InstantClientView|null>(null),[busy,setBusy]=useState(false),[chosenSlot,setChosenSlot]=useState("");
 const [error,setError]=useState(""),[notice,setNotice]=useState(""),[dutyDisabled,setDutyDisabled]=useState(false),[checked,setChecked]=useState(false);
 const scope=useRef(createInstantOperationScope()).current,anchor=useRef<InstantClientView|null>(null),retryKey=useRef<{intentID:string;key:string}|null>(null);
 const dispatch=view?.dispatch??null,fulfillment=view?.fulfillment??null,slots=view?.slots??[];
 const config=()=>({baseURL:window.location.origin});
 function apply(value:InstantClientView|null){anchor.current=value;setView(value);setChosenSlot(previous=>value?.slots.some(s=>s.id===previous)?previous:"");setError("");}
 function newIntent(){scope.invalidate();retryKey.current=null;apply(null);setIntent(null);setConfirmed(false);setText("");setTopic("");setNotice("");setError("");setBusy(false);}
 function handle(e:unknown){
  if(instantSessionLost(e)||(e instanceof InstantAPIError&&e.status===404&&anchor.current!==null)){newIntent();setChecked(true);setError("Сессия или доступ к заявке больше не подтверждены. Начните новый запрос.");return;}
  if(e instanceof InstantAPIError&&e.code==="DUTY_NOT_ENABLED"){setDutyDisabled(true);apply(null);setChecked(true);return;}
  setView(null);setChosenSlot("");setError(e instanceof Error?e.message:"Связь потеряна");
 }
 async function refresh(){const current=scope.read();if(!current)return;try{const next=await loadInstantClientView(config(),anchor.current?.dispatch??null,current);if(current()){apply(next);setChecked(true);}}catch(e){if(current())handle(e);}finally{scope.finishRead(current);}}
 useEffect(()=>{scope.invalidate();void refresh();const timer=window.setInterval(()=>{if(document.visibilityState==="visible"&&anchor.current)void refresh();},3000);const resumed=()=>{if(document.visibilityState==="visible"&&anchor.current)void refresh();};document.addEventListener("visibilitychange",resumed);return()=>{scope.invalidate();window.clearInterval(timer);document.removeEventListener("visibilitychange",resumed);};},[scope]);
 async function run(op:(current:()=>boolean)=>Promise<void>){const current=scope.write();if(!current)return;setBusy(true);setError("");setNotice("");try{await op(current);}catch(e){if(current())handle(e);}finally{if(current()){scope.finish(current);setBusy(false);}}}
 function create(){if(!checked)return;void run(async current=>{const next=await intentAPI("/help-intents",{free_text:text},current);if(!current())return;retryKey.current=null;apply(null);setIntent(next);setConfirmed(false);setTopic(next.topics[0]||"");setNotice("Проверьте тему запроса. Платформа не ставит диагнозы.");});}
 function confirm(){if(!intent||!topic)return;void run(async current=>{const next=await intentAPI("/help-intents/"+encodeURIComponent(intent.id)+"/confirm",{topics:[topic],goals:intent.goals,context:intent.context},current);if(!current())return;if(next.id!==intent.id||(intent.client_identity_id&&next.client_identity_id!==intent.client_identity_id))throw Error("DUTY_CLIENT_SCOPE_INVALID");setIntent(next);setConfirmed(true);setNotice("Запрос подтверждён. Можно обратиться к дежурному.");});}
 function request(){if(!intent||dutyDisabled)return;void run(async current=>{
  if(anchor.current&&(instantActive(anchor.current.dispatch.state)||instantBookingLive(anchor.current.booking)))throw Error("Сначала проверьте текущую заявку.");
  if(anchor.current&&!instantActive(anchor.current.dispatch.state)&&retryKey.current?.key===anchor.current.dispatch.request_key)retryKey.current=null;
  if(retryKey.current?.intentID!==intent.id){const key=await getInstantRequestKey(config(),current);if(!current())return;retryKey.current={intentID:intent.id,key};}
  const next=await createInstantDispatch(intent.id,retryKey.current.key,config(),current);if(!current())return;
  if(intent.client_identity_id&&next.client_identity_id!==intent.client_identity_id)throw Error("DUTY_CLIENT_SCOPE_INVALID");
  const value=await loadInstantClientView(config(),next,current);if(current())apply(value);
 });}
 function handoff(){const selected=slots.find(s=>s.id===chosenSlot);if(!dispatch||!selected)return;void run(async current=>{const next=await prepareInstantCanonicalBooking(dispatch,selected,config(),current);if(current()){apply(next);setNotice("Бронь R2 сохранена. Откройте подтверждённую запись для проверки оплаты и дальнейшего доступа.");}});}
 function cancel(){if(!dispatch||view?.booking)return;void run(async current=>{const next=await cancelInstantDispatch(dispatch,config(),current);if(current()){apply(next);retryKey.current=null;setNotice("Обращение отменено сервером. Платёж не выполнялся.");}});}
 const terminal=dispatch&&!instantActive(dispatch.state)&&!instantBookingLive(view?.booking);
 return <section aria-label="Быстрая консультация" style={styles.panel}>
  {dutyDisabled&&<p role="status" style={{padding:"12px 16px",border:"1px solid var(--apgic-color-line, #dce5f4)",borderRadius:11,background:"var(--apgic-color-soft, #edf4ff)"}}>Консультации «сейчас» пока не подключены. Вы можете выбрать специалиста и записаться на доступное время через <a href="/specialists">каталог специалистов</a>.</p>}
  {!intent&&!dispatch&&<>
   <label htmlFor="duty-description"><strong>С чем хотите обратиться?</strong></label>
   <textarea id="duty-description" value={text} onChange={e=>setText(e.target.value)} rows={4} maxLength={2000} placeholder="Опишите своими словами, что сейчас важно" style={{display:"block",width:"100%",marginTop:12}}/>
   <button type="button" style={styles.button} disabled={busy||!checked||!text.trim()} onClick={create}>Продолжить</button>
  </>}
  {intent&&!confirmed&&!dispatch&&<>
   <h2>Проверьте направление</h2>
   <p>Система предложила тему. Вы можете её исправить перед подтверждением.</p>
   <label htmlFor="duty-topic">Тема запроса</label>
   <select id="duty-topic" value={topic} onChange={e=>setTopic(e.target.value)} style={{display:"block",padding:10,width:"100%",marginTop:6}}>
    <option value="">Выберите тему</option>
    {[...new Set([...(intent.topics||[]),"anxiety","sleep","relationships","career"])].map(t=><option key={t} value={t}>{({anxiety:"Тревога и стресс",sleep:"Сон",relationships:"Отношения",career:"Карьера"} as Record<string,string>)[t]||t}</option>)}
   </select>
   <button type="button" style={styles.button} disabled={!topic||busy} onClick={confirm}>Подтвердить тему</button>
   <button type="button" style={{...styles.button,marginLeft:12}} onClick={newIntent}>Изменить описание</button>
  </>}
  {confirmed&&!dispatch&&<><h2>Запрос подтверждён</h2><p>Система направит предложение одному доступному квалифицированному специалисту. Время ответа ограничено.</p><button style={styles.button} type="button" disabled={busy||dutyDisabled||!checked||(!view&&!!anchor.current)} onClick={request}>Найти дежурного</button></>}
  {dispatch&&<div aria-live="polite">
   <h2>{dispatch.state==="OFFERED"?"Ожидаем ответ специалиста":dispatch.state==="ACCEPTED"?"Специалист ответил":dispatch.state==="UNFILLED"?"Свободного специалиста нет":dispatch.state==="DECLINED"?"Специалист не смог принять":dispatch.state==="EXPIRED"?"Предложение истекло":dispatch.state==="INVALIDATED"?"Предложение отозвано":"Статус предложения"}</h2>
   {dispatch.state==="OFFERED"&&<p>Предложение отправлено. Ожидание до {dispatch.expires_at?new Date(dispatch.expires_at).toLocaleTimeString("ru-RU"):"истечения предложения"}.</p>}
   {dispatch.state==="INVALIDATED"&&!view?.booking&&<p>Статус специалиста изменился. Данное предложение больше недействительно, к оплате или разговору по нему переходить нельзя.</p>}
   {(dispatch.state==="ACCEPTED"||view?.booking)&&<><p>Специалист принял запрос. Консультация начнётся только после канонической записи и подтверждённой оплаты.</p>{fulfillment?.booking_id&&<p>Бронь R2: {fulfillment.booking_state}. {view?.mayOpenConsultation?"Оплата и запись подтверждены; доступ к звонку проверяет R3.":"Оплата или допуск пока не подтверждены."}</p>}{!fulfillment?.booking_id&&<p>Бронь ещё не оформлена, платёж и комната недоступны.</p>}</>}
   {dispatch.state==="ACCEPTED"&&!fulfillment?.booking_id&&slots.length>0&&<div>
    <p>Доступные ближайшие слоты специалиста из канонического расписания R2:</p>
    <label htmlFor="duty-slot">Выберите время</label>
    <select id="duty-slot" value={chosenSlot} onChange={e=>setChosenSlot(e.target.value)}>
     <option value="">Выберите реальный слот</option>
     {slots.map(slot=><option key={slot.id} value={slot.id}>{new Date(slot.starts_at).toLocaleString("ru-RU")}</option>)}
    </select>
    <button type="button" style={styles.button} disabled={busy||!chosenSlot} onClick={handoff}>Создать бронь R2</button>
   </div>}
   {view?.booking&&<p><a href={"/bookings/"+encodeURIComponent(view.booking.booking_id)}>Открыть запись R2 и состояние оплаты</a></p>}
   {dispatch.price_minor&&<p>Цена предложения: <strong>{(dispatch.price_minor/100).toLocaleString("ru-RU")} {dispatch.currency}</strong>. Списание сейчас не выполняется.</p>}
   {["OFFERED","ACCEPTED"].includes(dispatch.state)&&!fulfillment?.booking_id&&<button style={styles.button} type="button" disabled={busy} onClick={cancel}>Отменить обращение</button>}
   {terminal&&(intent ? <button style={styles.button} type="button" disabled={busy||dutyDisabled||!checked||(!view&&!!anchor.current)} onClick={request}>Попробовать другого</button> : <button type="button" style={styles.button} onClick={newIntent}>Начать новый запрос</button>)}
   <p style={{fontSize:13}}>Состояние: {dispatch.state} · Следующее действие: {dispatch.next_action}</p>
  </div>}
  {notice&&<p role="status">{notice}</p>}
  {!view&&(!checked||anchor.current)&&<button type="button" disabled={busy} onClick={()=>void refresh()}>Проверить текущую заявку</button>}
  {error&&<p role="alert" style={{color:"#ba2525"}}>{error}</p>}
  <p style={{fontSize:13,marginTop:18}}>При экстренной угрозе жизни обратитесь в местную экстренную службу. APGIC не заменяет экстренную помощь.</p>
 </section>;
}
