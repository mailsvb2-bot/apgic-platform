import React,{useEffect,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,StyleSheet,Text,View} from "react-native";
import type {MobileDemandClientOptions} from "./mobile-demand-client.ts";
import type {MediaObservation} from "./diagnostics-center.ts";
import NativeConsultationCheckout from "./native-consultation-checkout.tsx";
import NativeConsultationAccess from "./native-consultation-access.tsx";
import {createInstantOperationScope,instantSessionLost,InstantAPIError,instantActive,instantBookingLive,getInstantRequestKey,createInstantDispatch,loadInstantClientView,loadInstantSpecialistView,prepareInstantCanonicalBooking,cancelInstantDispatch,updateInstantPresence,instantPresenceMessage,answerInstantDispatch,type InstantClientView,type InstantSpecialistView} from "./instant-now-client.ts";
const styles=StyleSheet.create({
  card:{marginVertical:12,padding:16,borderRadius:12,borderWidth:1,borderColor:"#aeb7c4",gap:12},
  title:{fontWeight:"700",fontSize:19,color:"#202a3c"},
  body:{color:"#202a3c",fontSize:15},
  action:{padding:12,borderRadius:8,borderWidth:1,borderColor:"#858e9c",minHeight:44,justifyContent:"center"},
  actionText:{color:"#202a3c",fontSize:15,fontWeight:"600"},
  error:{color:"#a22020",fontWeight:"600"},
  detail:{fontSize:13,color:"#364451"},
  selected:{borderColor:"#2355a4",borderWidth:2},
});


export function InstantNowSurface({intentID,options,enabled,consultationEnabled=false,initialMode="client",onMediaObservation}:{
 intentID?:string;options:MobileDemandClientOptions;enabled:boolean;consultationEnabled?:boolean;
 initialMode?:"client"|"specialist";onMediaObservation?:(value:MediaObservation|null)=>void;
}){
 const [mode,setMode]=useState<"client"|"specialist">(initialMode),[client,setClient]=useState<InstantClientView|null>(null),[specialist,setSpecialist]=useState<InstantSpecialistView|null>(null);
 const [selectedSlot,setSelectedSlot]=useState(""),[selected,setSelected]=useState("");
 const [busy,setBusy]=useState(false),[checked,setChecked]=useState(false),[blocked,setBlocked]=useState(false),[error,setError]=useState(""),[message,setMessage]=useState("");
 const [openBooking,setOpenBooking]=useState<string|null>(null);
 const scope=useRef(createInstantOperationScope()).current,anchor=useRef<InstantClientView|null>(null),owner=useRef(""),retry=useRef<{intentID:string;key:string}|null>(null),noticeVersion=useRef<number|null>(null);
 const dispatch=client?.dispatch,fulfillment=client?.fulfillment,presence=specialist?.presence,handoffSlots=client?.slots??[],offers=specialist?.offers??[],inbox=specialist?.inbox??[];
 function clear(){scope.invalidate();noticeVersion.current=null;anchor.current=null;owner.current="";retry.current=null;setClient(null);setSpecialist(null);setSelectedSlot("");setSelected("");setOpenBooking(null);setBusy(false);setChecked(false);setBlocked(false);setError("");setMessage("");}
 useLayoutEffect(()=>{clear();return()=>scope.invalidate();},[mode,enabled,options.baseURL,options.sessionCookie,intentID]);
 function applyClient(value:InstantClientView|null){anchor.current=value;setClient(value);setSelectedSlot(previous=>value?.slots.some(x=>x.id===previous)?previous:"");setChecked(true);setError("");}
 function applySpecialist(value:InstantSpecialistView){if(owner.current&&owner.current!==value.presence.specialist_identity_id){clear();setBlocked(true);setError("Аккаунт изменился. Откройте дежурство заново.");return;}if(noticeVersion.current!==null&&noticeVersion.current!==value.presence.version){noticeVersion.current=null;setMessage("");}owner.current=value.presence.specialist_identity_id;setSpecialist(value);setChecked(true);setError("");setSelected(previous=>value.offers.some(x=>x.id===previous&&x.state==="ACTIVE")?previous:value.offers.find(x=>x.id===value.presence.offer_id&&x.state==="ACTIVE")?.id??value.offers.find(x=>x.state==="ACTIVE")?.id??"");}
 function unavailable(cause:unknown){noticeVersion.current=null;setMessage("");if(instantSessionLost(cause)||(cause instanceof InstantAPIError&&cause.status===404&&anchor.current!==null)){clear();setBlocked(true);setError("Сессия или доступ к заявке больше не подтверждены. Откройте раздел заново.");return;}if(cause instanceof InstantAPIError&&cause.code==="DUTY_NOT_ENABLED"){clear();setBlocked(true);setError("Консультации сейчас пока не подключены.");return;}setClient(null);setSpecialist(null);setSelectedSlot("");setSelected("");setError(cause instanceof Error?cause.message:"Нет связи с дежурством");}
 async function refresh(){if(!enabled||blocked||openBooking)return;const current=scope.read();if(!current)return;try{if(mode==="client"){const next=await loadInstantClientView(options,anchor.current?.dispatch??null,current);if(current())applyClient(next);}else{const next=await loadInstantSpecialistView(options,current);if(current())applySpecialist(next);}}catch(e){if(current())unavailable(e);}finally{scope.finishRead(current);}}
 useEffect(()=>{if(!enabled||blocked||openBooking)return;void refresh();const timer=setInterval(()=>{if(AppState.currentState==="active"&&(mode==="specialist"||anchor.current||!checked))void refresh();},3000);const resumed=AppState.addEventListener("change",state=>{if(state==="active")void refresh();});return()=>{clearInterval(timer);resumed.remove();};},[mode,enabled,blocked,openBooking,options.baseURL,options.sessionCookie,intentID,checked]);
 async function run(op:(current:()=>boolean)=>Promise<void>){const current=scope.write();if(!current)return;setBusy(true);setError("");setMessage("");noticeVersion.current=null;try{await op(current);}catch(e){if(current())unavailable(e);}finally{if(current()){scope.finish(current);setBusy(false);}}}
 function send(){if(!intentID||!enabled||blocked||!checked)return;void run(async current=>{if(anchor.current&&(instantActive(anchor.current.dispatch.state)||instantBookingLive(anchor.current.booking)))throw Error("Сначала проверьте текущую заявку.");if(anchor.current&&!instantActive(anchor.current.dispatch.state)&&retry.current?.key===anchor.current.dispatch.request_key)retry.current=null;if(retry.current?.intentID!==intentID){const key=await getInstantRequestKey(options,current);if(!current())return;retry.current={intentID,key};}const next=await createInstantDispatch(intentID,retry.current.key,options,current);if(!current())return;const result=await loadInstantClientView(options,next,current);if(current())applyClient(result);});}
 function handoff(){const slot=client?.slots.find(x=>x.id===selectedSlot);if(!dispatch||!slot)return;void run(async current=>{const next=await prepareInstantCanonicalBooking(dispatch,slot,options,current);if(current()){applyClient(next);setMessage("Бронь подтверждена сервером. Оплата и доступ к консультации проверяются отдельно.");}});}
 function cancelPending(){if(!dispatch||client?.booking)return;void run(async current=>{const next=await cancelInstantDispatch(dispatch,options,current);if(current()){applyClient(next);retry.current=null;setMessage("Обращение отменено сервером. Платёж не выполнялся.");}});}
 function update(available:boolean){void run(async current=>{if(!specialist)return;const next=await updateInstantPresence(selected,available,specialist.presence,options,current);if(current()){applySpecialist(next.view);if(current()){noticeVersion.current=next.view.presence.version;setMessage(instantPresenceMessage(next));}}});}
 function answer(id:string,accept:boolean){void run(async current=>{if(!specialist)return;const next=await answerInstantDispatch(id,accept,specialist.presence.specialist_identity_id,options,current);if(current()){applySpecialist(next);if(current())setMessage(accept?"Предложение принято. Запись и оплата проверяются отдельно.":"Предложение отклонено.");}});}
 function openConsultation(){if(!consultationEnabled||!dispatch)return;void run(async current=>{const fresh=await loadInstantClientView(options,dispatch,current);if(!current())return;applyClient(fresh);if(!fresh?.mayOpenConsultation||!fresh.booking)throw Error("Оплата или доступ к консультации ещё не подтверждены.");setOpenBooking(fresh.booking.booking_id);});}
 function switchMode(next:"client"|"specialist"){if(next!==mode){clear();setMode(next);}}
 const choice=(label:string,onPress:()=>void,disabled=false,selectedMode=false)=><Pressable
   key={label} accessibilityRole="button" accessibilityLabel={label} disabled={busy||disabled}
   onPress={onPress} style={[styles.action,selectedMode?styles.selected:null]}>
    <Text style={styles.actionText}>{label}</Text>
   </Pressable>;
 return <View style={styles.card} accessibilityLabel="Дежурная консультация APGIC">
  <Text style={styles.title}>Консультация сейчас · Duty/Now</Text>
  <Text style={styles.body}>Выберите способ использования. Дежурство не означает подтверждённой оплаты или готовности комнаты.</Text>
  <View style={{flexDirection:"row",gap:8,flexWrap:"wrap"}}>
   {choice("Для клиента",()=>switchMode("client"),!!openBooking,mode==="client")}
   {choice("Я специалист",()=>switchMode("specialist"),!!openBooking,mode==="specialist")}
  </View>
  {openBooking?<NativeConsultationAccess key={openBooking} baseURL={options.baseURL} sessionCookie={options.sessionCookie} ownedBookingID={openBooking} enabled={enabled&&consultationEnabled} onMediaObservation={onMediaObservation} onClose={()=>setOpenBooking(null)}/>:mode==="client"? <>
    {!intentID&&<Text style={styles.body}>Сначала опишите запрос и подтвердите его темы выше.</Text>}
    {choice("Найти специалиста сейчас",()=>void send(),!enabled||blocked||!checked||!intentID||!!anchor.current&&(instantActive(anchor.current.dispatch.state)||instantBookingLive(anchor.current.booking)))}
    {dispatch&&<>
     <Text accessibilityLabel={"native-duty-state:"+dispatch.state} style={styles.body}>
      {dispatch.state==="OFFERED"?"Ожидаем ответа специалиста":
       dispatch.state==="ACCEPTED"?"Специалист согласился. Требуется реальная внешняя оплата; комната пока закрыта.":
       dispatch.state==="UNFILLED"?"Нет подходящих дежурных. Можно записаться на другое время.":
       dispatch.state==="EXPIRED"?"Время предложения истекло.":
       dispatch.state==="CANCELLED"?"Обращение отменено. Можно начать новый запрос.":
       dispatch.state==="INVALIDATED"?"Предложение отозвано из-за изменения допуска или доступности специалиста. Можно выбрать другого.":
       "Предложение отклонено. Попробуйте снова или выберите запись."}
     </Text>
     {dispatch.price_minor? <Text style={styles.detail}>Стоимость предложения: {(dispatch.price_minor/100).toLocaleString("ru-RU")} {dispatch.currency}</Text>:null}
     {(dispatch.state==="ACCEPTED"||client?.booking)&&<Text style={styles.detail}>{fulfillment?.booking_id ? ("R2 запись: "+fulfillment.booking_state+" · "+(client?.mayOpenConsultation?"Оплата подтверждена; R3 проверяет доступ отдельно.":"Оплата ожидает проверки провайдера.")) : "Каноническая бронь R2 ещё не оформлена."}</Text>}
     {dispatch.state==="ACCEPTED" && !fulfillment?.booking_id && handoffSlots.length>0 && <>
       <Text style={styles.body}>Выберите ближайшее время из реального расписания R2:</Text>
       {handoffSlots.map(slot=>choice(
         new Date(slot.starts_at).toLocaleString("ru-RU"),
         ()=>setSelectedSlot(slot.id),false,selectedSlot===slot.id,
       ))}
       {choice("Создать бронь R2",()=>void handoff(),!selectedSlot)}
     </>}
     {client?.hold?<NativeConsultationCheckout key={client.hold.id+":"+client.hold.booking_id} baseURL={options.baseURL} sessionCookie={options.sessionCookie} hold={client.hold} onChanged={()=>void refresh()} onConfirmed={consultationEnabled?openConsultation:undefined} onSessionLost={()=>{clear();setBlocked(true);setError("Войдите в аккаунт APGIC.");}}/>:null}
     {client?.mayOpenConsultation?choice("Открыть подтверждённую консультацию",openConsultation,!consultationEnabled):null}
     <Text style={styles.detail}>Следующий шаг: {dispatch.next_action} · Доступ к комнате: закрыт</Text>
     {["OFFERED","ACCEPTED"].includes(dispatch.state)&&!fulfillment?.booking_id&&choice("Отменить обращение",()=>void cancelPending(),!enabled)}
    </>}
  </>:<>
   <Text style={styles.body}>Доступность подтверждается только для действующего квалифицированного предложения.</Text>
   <Text style={styles.body}>Статус: {presence?.state||"Не загружен"}</Text>
   {offers.filter(o=>o.state==="ACTIVE").map(o=>choice(
    o.topic_id+" · "+(o.price_minor/100).toLocaleString("ru-RU")+" "+o.currency,
    ()=>setSelected(o.id),false,selected===o.id,
   ))}
   {offers.length===0&&<Text style={styles.body}>Создайте опубликованное ценовое предложение в кабинете специалиста.</Text>}
   {choice("Принимать сейчас",()=>void update(true),!enabled||!selected||!specialist)}
   {choice("Завершить дежурство",()=>void update(false),!enabled||!specialist)}
   <Text style={styles.title}>Предложения</Text>
   {inbox.length===0&&<Text style={styles.body}>Предложений пока нет.</Text>}
   {inbox.map(d=><View style={styles.card} key={d.id}>
    <Text style={styles.body}>{d.topic_id} · {d.state}</Text>
    {d.price_minor?<Text style={styles.detail}>{(d.price_minor/100).toLocaleString("ru-RU")} {d.currency}</Text>:null}
    {d.state==="OFFERED"&&<>
      {choice("Принять запрос",()=>void answer(d.id,true),!enabled)}
      {choice("Отклонить запрос",()=>void answer(d.id,false),!enabled)}
    </>}
   </View>)}
  </>}
  {!blocked&&!openBooking&&(!checked||(!client&&!specialist&&!!anchor.current))?choice("Проверить текущую заявку",()=>void refresh(),!enabled):null}
  {message?<Text accessibilityRole="alert" style={styles.body}>{message}</Text>:null}
  {error?<Text accessibilityRole="alert" style={styles.error}>{error}</Text>:null}
  <Text style={styles.detail}>Экстренная помощь недоступна в APGIC. При непосредственной угрозе жизни обращайтесь в местные экстренные службы.</Text>
 </View>;
}
