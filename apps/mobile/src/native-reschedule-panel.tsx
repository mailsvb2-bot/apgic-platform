import {personalDateTime} from "../../../packages/contracts/src/client-personal.ts";
import React,{useLayoutEffect,useRef,useState} from "react";
import {AppState,Linking,Pressable,Text,TextInput,View} from "react-native";
import {absoluteRescheduleDraft,rescheduleDeviceZone,rescheduleAnchorMatches,relativeRescheduleDraft,relativeDraftMatches,requireRescheduleDecisionReceipt,type RelativeRescheduleDraft,rescheduleAppointmentChanged,rescheduleLabels,type RescheduleSnapshot,type RescheduleRequest,type RescheduleAppointment} from "../../../packages/contracts/src/booking-reschedule-request.ts";
import {openNativeBookingCalendar} from "./native-booking-calendar.ts";
import {decideReschedule,proposeReschedule,readReschedules,rescheduleKey,type RescheduleSession} from "./booking-reschedule-client.ts";

const action={padding:12,borderWidth:1,borderRadius:8,minHeight:48};
export default function NativeReschedulePanel({baseURL,sessionCookie,bookingID,expectedIdentity,startsAt,endsAt,labelContext,onChanged,onSessionLost,onUnavailable}:RescheduleSession&{bookingID:string;expectedIdentity:string;startsAt:string;endsAt:string;labelContext?:string;onChanged:(appointment:RescheduleAppointment)=>void;onSessionLost:()=>void;onUnavailable?:(bookingID:string)=>void}){
 const [open,setOpen]=useState(false),[time,setTime]=useState(""),[snapshot,setSnapshot]=useState<RescheduleSnapshot|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState("");
 const [direction,setDirection]=useState<"earlier"|"later">("later"),[days,setDays]=useState("0"),[hours,setHours]=useState("0"),[minutes,setMinutes]=useState("0"),[relative,setRelative]=useState<RelativeRescheduleDraft|null>(null);
 const epoch=useRef(0),working=useRef(false),retry=useRef<{start:string;key:string}|null>(null);
 const absoluteAnchor=useRef<RescheduleAppointment|null>(null);
 const absoluteZone=useRef<string|null>(null);
 const clearAbsolute=()=>{absoluteAnchor.current=null;absoluteZone.current=null;setTime("");};
 const parent=useRef({startsAt,endsAt,onChanged,onSessionLost,onUnavailable});parent.current={startsAt,endsAt,onChanged,onSessionLost,onUnavailable};
 useLayoutEffect(()=>{epoch.current++;working.current=false;retry.current=null;setOpen(false);setSnapshot(null);clearAbsolute();setRelative(null);setDays("0");setHours("0");setMinutes("0");setDirection("later");setBusy(false);setError("");return()=>{epoch.current++;};},[bookingID,expectedIdentity,baseURL,sessionCookie]);
 const session={baseURL,sessionCookie},rows=snapshot?.requests??[];
 const incoming=rows.filter(q=>q.state==="PENDING"&&!q.mine).length;
 const active=snapshot?.booking.state==="CONFIRMED"&&Date.parse(snapshot.booking.starts_at)>Date.now()+15*60000;
 const format=(s:string)=>personalDateTime(s,rescheduleDeviceZone());
 const context=[labelContext,format(startsAt)].filter(Boolean).join(" · ");
 const label=(action:string)=>action+": "+context;
 const actions={ACCEPTED:"Согласиться",DECLINED:"Отклонить",CANCELLED:"Отозвать"};
 function unavailable(cause:unknown){
  setSnapshot(null);clearAbsolute();setRelative(null);
  const reason=cause instanceof Error?cause.message:"";
  if(reason==="RESCHEDULE_SESSION_LOST"||reason==="RESCHEDULE_BOOKING_UNAVAILABLE"){
   epoch.current++;working.current=false;retry.current=null;setOpen(false);setBusy(false);
   if(reason==="RESCHEDULE_SESSION_LOST")parent.current.onSessionLost();
   // 404 can also be a foreign booking after an account switch. Revalidate
   // the parent owner without destructively remounting an unchanged view.
   else parent.current.onUnavailable?.(bookingID);
  }
  setError(reason==="RESCHEDULE_SESSION_LOST"?"Сессия истекла.":reason==="RESCHEDULE_BOOKING_UNAVAILABLE"?"Запись больше недоступна.":"Не удалось проверить актуальное время записи. Обновите предложения.");
 }
 const refresh=async(current:()=>boolean,receiptID?:string)=>{
  try{
   const value=await readReschedules(session,bookingID,current,fetch,receiptID);
   if(!current())return null;
   const stale=absoluteAnchor.current&&!rescheduleAnchorMatches(absoluteAnchor.current,value.booking);
  if(stale){clearAbsolute();retry.current=null;}
  setSnapshot(value);setRelative(draft=>draft&&relativeDraftMatches(draft,value.booking)?draft:null);setError(stale?"Исходное время записи изменилось. Введите новую дату заново.":"");
   const p=parent.current;
   if(rescheduleAppointmentChanged(value,p.startsAt,p.endsAt))p.onChanged(value.booking);
   return value;
  }catch(cause){if(current())unavailable(cause);throw cause;}
 };
 useLayoutEffect(()=>{
  let alive=true;
  const poll=async()=>{
   if(working.current)return;
   const e=++epoch.current,current=()=>alive&&e===epoch.current;
   try{await refresh(current);}catch{/* unconfirmed data already removed */}
  };
  void poll();const timer=setInterval(()=>{if(AppState.currentState==="active")void poll();},60000);
  const resumed=AppState.addEventListener("change",state=>{if(state==="active")void poll();});
  return()=>{alive=false;clearInterval(timer);resumed.remove();};
 },[baseURL,sessionCookie,bookingID,expectedIdentity]);
 const run=async(op:(current:()=>boolean)=>Promise<void>)=>{
  if(working.current)return;working.current=true;const e=++epoch.current,current=()=>e===epoch.current;
  setError("");setBusy(true);
  try{await op(current);}catch(cause){if(current()){
   if(cause instanceof Error&&["RESCHEDULE_SESSION_LOST","RESCHEDULE_BOOKING_UNAVAILABLE"].includes(cause.message))unavailable(cause);
   else setError(cause instanceof Error?cause.message:"Не удалось выполнить действие.");
  }}
  finally{if(current()){working.current=false;setBusy(false);}}
 };
 const captureAbsoluteAnchor=()=>{if(snapshot&&active&&!absoluteAnchor.current){absoluteAnchor.current={...snapshot.booking};absoluteZone.current=rescheduleDeviceZone();}};
 const changeAbsolute=(value:string)=>{
  // datetime-local may emit an empty intermediate value while typing. The
  // editing episode stays anchored until explicitly invalidated or submitted.
  if(!snapshot||!active){clearAbsolute();return;}
  if(absoluteAnchor.current&&!rescheduleAnchorMatches(absoluteAnchor.current,snapshot.booking)){
   clearAbsolute();retry.current=null;setError("Исходное время записи изменилось. Введите новую дату заново.");return;
  }
  captureAbsoluteAnchor();
  setTime(value);
 };
 const calculateShift=()=>{setRelative(null);setError("");try{if(!snapshot)throw Error("Актуальное время записи не подтверждено.");setRelative(relativeRescheduleDraft(snapshot.booking,direction,days,hours,minutes));}catch(cause){setError(cause instanceof Error?cause.message:"Не удалось рассчитать перенос.");}};
 const propose=(draft?:RelativeRescheduleDraft)=>void run(async current=>{
  if(!draft&&absoluteZone.current!==rescheduleDeviceZone()){clearAbsolute();retry.current=null;throw Error("Часовой пояс изменился. Введите новую дату заново.");}
  const selected=draft??(absoluteAnchor.current?absoluteRescheduleDraft(absoluteAnchor.current,time.trim().replace(" ","T"),absoluteZone.current??undefined):null);
  if(!selected||!relativeDraftMatches(selected,snapshot?.booking))throw Error("Запись изменилась. Введите новую дату или рассчитайте перенос заново.");
  const operation=JSON.stringify(selected);
  if(retry.current?.start!==operation){const key=await rescheduleKey(session,bookingID,current);if(!current())return;retry.current={start:operation,key};}
  await proposeReschedule(session,bookingID,retry.current!.key,selected,current);
  if(!current())return;retry.current=null;clearAbsolute();setRelative(null);await refresh(current);
 });
 const decide=async(row:RescheduleRequest,decision:"ACCEPTED"|"DECLINED"|"CANCELLED",current:()=>boolean)=>{
  let problem:unknown=null;
  try{await decideReschedule(session,bookingID,row,decision,current);}catch(cause){problem=cause;}
  if(!current())return;
  if(problem instanceof Error&&["RESCHEDULE_SESSION_LOST","RESCHEDULE_BOOKING_UNAVAILABLE"].includes(problem.message))throw problem;
  const readback=await refresh(current,row.id);
  if(!current())return;
  const result=readback?.requests.find(q=>q.id===row.id);
  try{if(!result)throw new Error("Решение пока не подтверждено сервером.");requireRescheduleDecisionReceipt(result,row,decision);}catch{throw problem??new Error("Решение пока не подтверждено сервером.");}
 };
 return <View style={{gap:7,paddingVertical:8}}>
  <Pressable accessibilityRole="button" accessibilityLabel={label(open?"Скрыть предложения":"Перенести консультацию / предложения")} accessibilityState={{expanded:open,disabled:busy,busy}} disabled={busy} style={action} onPress={()=>{if(open)setOpen(false);else{setOpen(true);void run(async current=>{await refresh(current);});}}}><Text>{open?"Скрыть предложения":"Перенести консультацию / предложения"}</Text></Pressable>
  {incoming>0&&<Text accessibilityRole="summary" accessibilityLiveRegion="polite">На согласование: {incoming}</Text>}
  {snapshot?.booking.state==="CONFIRMED"&&Date.parse(snapshot.booking.ends_at)>Date.now()&&<Pressable accessibilityRole="button" disabled={busy} style={action} onPress={()=>void run(async current=>{
   const fresh=await refresh(current);
   if(!current())return;
   if(!fresh||fresh.booking.state!=="CONFIRMED"||Date.parse(fresh.booking.ends_at)<=Date.now())throw Error("Экспорт записи больше недоступен.");
   try{await openNativeBookingCalendar(session,fresh.booking,expectedIdentity,current,url=>Linking.openURL(url));}
   catch(cause){if(!current())return;if(cause instanceof Error&&["CALENDAR_SESSION_CHANGED","PERSONAL_SCOPE_SESSION_LOST","PERSONAL_SESSION_CHANGED"].includes(cause.message))throw Error("RESCHEDULE_SESSION_LOST");
    throw Error("Не удалось подтвердить актуальный файл календаря. Проверьте запись и повторите.");}
  })}><Text>Экспорт .ics в браузере (может потребоваться вход)</Text></Pressable>}
  {!open&&error&&<Text accessibilityRole="summary" accessibilityLiveRegion="polite">{error}</Text>}
  {open&&<>
   {snapshot?<Text accessibilityLiveRegion="polite">Текущая запись: {format(snapshot.booking.starts_at)} — {format(snapshot.booking.ends_at)}. {snapshot.booking.state==="CONFIRMED"?"Подтверждена.":"Перенос недоступен."}</Text>:<Text>Актуальное время записи не подтверждено.</Text>}
   <Text>Новая дата и время (часовой пояс устройства). Запись и оплата сохраняются до согласия другой стороны. Перенос возможен до начала встречи с действующим защитным интервалом 15 минут.</Text>
   <TextInput accessibilityLabel={label("Новая дата и время")} placeholder="2027-01-15 14:37" value={time} editable={!busy&&!!active} onFocus={captureAbsoluteAnchor} onChangeText={changeAbsolute} style={{padding:12,borderWidth:1,borderRadius:8}}/>
   <Pressable accessibilityRole="button" accessibilityLabel={label("Предложить перенос")} accessibilityState={{disabled:busy||!active||!time,busy}} disabled={busy||!active||!time} style={action} onPress={()=>propose()}><Text>Предложить перенос</Text></Pressable>
   <Text accessibilityRole="header">Перенести относительно текущей записи</Text>
   {(["later","earlier"] as const).map(value=><Pressable key={value} accessibilityRole="radio" accessibilityState={{checked:direction===value,disabled:busy||!active}} disabled={busy||!active} style={action} onPress={()=>{setDirection(value);setRelative(null);}}><Text>{value==="later"?"На более позднее время":"На более раннее время"}</Text></Pressable>)}
   {([["Дней",days,setDays],["Часов",hours,setHours],["Минут",minutes,setMinutes]] as const).map(([name,value,set])=><View key={name}><Text>{name}</Text><TextInput accessibilityLabel={label(name+" переноса")} keyboardType="number-pad" editable={!busy&&!!active} value={value} onChangeText={v=>{set(v);setRelative(null);}} style={action}/></View>)}
   <Text>Один день = 24 часа. При смене часового пояса проверьте точную дату.</Text>
   <Pressable accessibilityRole="button" accessibilityLabel={label("Рассчитать новую дату")} disabled={busy||!active} style={action} onPress={calculateShift}><Text>Рассчитать новую дату</Text></Pressable>
   {relative&&<><Text accessibilityLiveRegion="polite">Предлагаемое время: {format(relative.proposed_start)}</Text><Pressable accessibilityRole="button" accessibilityLabel={label("Предложить рассчитанный перенос")} disabled={busy||!active} style={action} onPress={()=>propose(relative)}><Text>Предложить рассчитанный перенос</Text></Pressable></>}
   <Pressable accessibilityRole="button" accessibilityLabel={label("Обновить предложения")} accessibilityState={{disabled:busy,busy}} disabled={busy} style={action} onPress={()=>void run(async current=>{await refresh(current);})}><Text>Обновить предложения</Text></Pressable>
   {error&&<Text accessibilityRole="alert" accessibilityLiveRegion="assertive">{error}</Text>}
   {rows.map(row=><View key={row.id} style={{gap:5}}>
    <Text>{row.mine?"Ваше предложение":"Предложение второй стороны"}: {format(row.original_start)} → {format(row.proposed_start)}. {rescheduleLabels[row.state]}</Text>
    {active&&row.state==="PENDING"&&(row.mine?["CANCELLED"] as const:["ACCEPTED","DECLINED"] as const).map(decision=><Pressable key={decision} accessibilityRole="button" accessibilityLabel={label(actions[decision])+"; "+format(row.original_start)+" → "+format(row.proposed_start)} accessibilityState={{disabled:busy,busy}} disabled={busy} style={action} onPress={()=>void run(current=>decide(row,decision,current))}><Text>{actions[decision]}</Text></Pressable>)}
   </View>)}
  </>}
 </View>;
}
