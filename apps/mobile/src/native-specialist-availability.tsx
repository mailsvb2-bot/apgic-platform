import React,{useEffect,useLayoutEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,TextInput,View} from "react-native";
import {nativeScheduleRequest,nativeScheduleJSON,nativeReadSchedulePolicy,nativeReadCalendarEntries as readEntries} from "./native-specialist-availability-client.ts";
import {readNativeSpecialistCalendarOwner} from "./native-specialist-workspace.ts";
import type {RescheduleSession} from "./booking-reschedule-client.ts";
import {calendarMonth,calendarDay,calendarLocalDateTime,calendarDateLabel,calendarMonthRange,calendarLocalISO,calendarExactRange,parseCalendarOffers,exactCurrentSlot,initialSchedulePolicy,schedulePolicyValid,sameSchedulePolicy,schedulePolicySame,conditionalSchedulePolicyRequest,conditionalScheduleSlotRequest,scheduleMutationAcknowledged,scheduleCreateMutationAcknowledged,scheduleMutationDefinitive,ScheduleConflict,scheduleMinuteText,parseScheduleMinute,validCalendarUUID,type CalendarEntry,type CalendarOffer,type SchedulePolicy} from "../../../packages/contracts/src/specialist-calendar.ts";
const button={padding:12,borderWidth:1,borderRadius:8,minHeight:48};
const input={padding:12,borderWidth:1,borderRadius:8};
const minuteFields=["start_minute","end_minute","break_start","break_end","duty_start","duty_end","priority_start","priority_end"] as const;
const fieldLabels=["Начало рабочего дня","Конец рабочего дня","Начало перерыва","Конец перерыва","Начало дежурства","Конец дежурства","Начало предпочтительного времени","Конец предпочтительного времени"];
function NativePolicyEditor({policy,disabled,onSave}:{policy:SchedulePolicy|null;disabled:boolean;onSave:(p:SchedulePolicy)=>void}){
 const fresh=policy??initialSchedulePolicy("UTC");
 const [show,setShow]=useState(false),[zone,setZone]=useState(fresh.timezone),[days,setDays]=useState(fresh.working_days),[max,setMax]=useState(String(fresh.max_meetings)),[times,setTimes]=useState(()=>minuteFields.map(k=>scheduleMinuteText(fresh[k]))),[error,setError]=useState("");
 const signature=JSON.stringify(fresh);
 useEffect(()=>{setZone(fresh.timezone);setDays(fresh.working_days);setMax(String(fresh.max_meetings));setTimes(minuteFields.map(k=>scheduleMinuteText(fresh[k])));setError("");},[signature]);
 const save=()=>{
  const values=times.map(parseScheduleMinute);
  if(values.some(x=>x===null)||!/^\d{1,3}$/.test(max)){setError("Укажите часы ЧЧ:ММ и целый лимит встреч.");return;}
  const draft={...fresh,timezone:zone.trim(),working_days:days,max_meetings:Number(max)};
  minuteFields.forEach((key,i)=>{draft[key]=values[i]!;});
  if(!schedulePolicyValid(draft)){setError("Проверьте часовой пояс, дни и интервалы. 00:00–00:00 отключает необязательный интервал.");return;}
  setError("");onSave(draft);
 };
 return <View style={{gap:8}}>
  <Pressable accessibilityRole="button" disabled={disabled} style={button} onPress={()=>setShow(!show)}><Text>{show?"Закрыть рабочее время":"Настроить рабочее время"}</Text></Pressable>
  {show&&<>
   <Text>Часовой пояс IANA</Text><TextInput accessibilityLabel="Часовой пояс специалиста" value={zone} editable={!disabled} onChangeText={setZone} style={input} autoCapitalize="none"/>
   <View style={{flexDirection:"row",flexWrap:"wrap",gap:6}}>{["Пн","Вт","Ср","Чт","Пт","Сб","Вс"].map((day,i)=><Pressable key={day} accessibilityRole="checkbox" accessibilityState={{checked:Boolean(days&(1<<i))}} disabled={disabled} style={button} onPress={()=>setDays(days^(1<<i))}><Text>{day}{days&(1<<i)?" ✓":""}</Text></Pressable>)}</View>
   {minuteFields.map((key,i)=><View key={key}><Text>{fieldLabels[i]}</Text><TextInput accessibilityLabel={fieldLabels[i]} value={times[i]} editable={!disabled} onChangeText={v=>setTimes(previous=>previous.map((t,j)=>i===j?v:t))} style={input} placeholder="ЧЧ:ММ"/></View>)}
   <Text>00:00–00:00 отключает перерыв, дежурство или предпочтительное время. 24:00 означает конец суток.</Text>
   <Text>Максимум встреч в день</Text><TextInput accessibilityLabel="Максимум встреч в день" value={max} editable={!disabled} onChangeText={setMax} keyboardType="number-pad" style={input}/>
   {error&&<Text accessibilityRole="alert">{error}</Text>}
   <Pressable accessibilityRole="button" disabled={disabled} style={button} onPress={save}><Text>Сохранить политику</Text></Pressable>
  </>}
 </View>;
}
export default function NativeSpecialistAvailability(session:RescheduleSession){
 const [open,setOpen]=useState(false),[owner,setOwner]=useState<string|null>(null),[policy,setPolicy]=useState<SchedulePolicy|null>(null),[month,setMonth]=useState(()=>calendarMonth("UTC")),[entries,setEntries]=useState<CalendarEntry[]>([]),[offers,setOffers]=useState<CalendarOffer[]>([]);
 const [stale,setStale]=useState(false);
 const [busy,setBusy]=useState(false),[error,setError]=useState(""),[message,setMessage]=useState(""),[form,setForm]=useState(false),[editing,setEditing]=useState<CalendarEntry|null>(null),[removeEntry,setRemoveEntry]=useState<CalendarEntry|null>(null),[offer,setOffer]=useState(""),[start,setStart]=useState(""),[end,setEnd]=useState("");
 const epoch=useRef(0),lock=useRef(false),opened=useRef(false),ownerRef=useRef<string|null>(null),monthRef=useRef(month);
 const zone=policy?.timezone??"UTC";
 const reset=(forget=false)=>{if(forget)ownerRef.current=null;setOwner(null);setPolicy(null);setEntries([]);setOffers([]);setForm(false);setEditing(null);setRemoveEntry(null);setOffer("");setStart("");setEnd("");setBusy(false);lock.current=false;setError("");setMessage("");};
 useLayoutEffect(()=>{
  opened.current=false;epoch.current++;reset(true);setOpen(false);
  const sub=AppState.addEventListener("change",state=>{epoch.current++;reset();if(state==="active"&&opened.current)void load(monthRef.current);});
  return()=>{sub.remove();opened.current=false;epoch.current++;};
 },[session.baseURL,session.sessionCookie]);
 const active=()=>AppState.currentState==="active";
 const scoped=()=>{const generation=epoch.current;return()=>epoch.current===generation&&active()&&opened.current;};
 const fail=(cause:unknown,current:()=>boolean)=>{if(current()){if(cause instanceof ScheduleConflict){setStale(true);setForm(false);setEditing(null);setRemoveEntry(null);setEntries([]);setOffers([]);}if(cause instanceof Error&&["Сессия специалиста изменилась.","WORKSPACE_CONTEXT_CHANGED"].includes(cause.message)){epoch.current++;reset(true);}setError(cause instanceof Error&&cause.message==="WORKSPACE_CONTEXT_CHANGED"?"Кабинет изменился. Закройте и откройте его заново.":cause instanceof Error?cause.message:"Не удалось выполнить действие.");}};
 const load=async(m?:string)=>{
  if(lock.current||!active()||!opened.current)return;const current=scoped();lock.current=true;setBusy(true);setError("");
  try{
   const identity=await readNativeSpecialistCalendarOwner(session,current);if(!current())return;
   if(ownerRef.current&&ownerRef.current!==identity)throw Error("WORKSPACE_CONTEXT_CHANGED");
   const observed=await nativeReadSchedulePolicy(session,identity,current),z=observed?.timezone??"UTC",target=m??calendarMonth(z);
   const snapshot=await readEntries(session,identity,current,calendarMonthRange(target,z));
   const res=await nativeScheduleRequest(session,"/v1/specialist/offers",identity,current);
   const list=res.ok?parseCalendarOffers(await nativeScheduleJSON(res,current)):null;if(!list)throw Error("Не удалось подтвердить доступные услуги.");
   if(await readNativeSpecialistCalendarOwner(session,current)!==identity)throw Error("WORKSPACE_CONTEXT_CHANGED");
   const currentPolicy=await nativeReadSchedulePolicy(session,identity,current);if(!schedulePolicySame(currentPolicy,observed))throw new ScheduleConflict();
   if(current()){setStale(false);ownerRef.current=identity;monthRef.current=target;setOwner(identity);setPolicy(observed);setMonth(target);setEntries(snapshot);setOffers(list.filter(o=>o.state==="ACTIVE"));}
  }catch(cause){fail(cause,current);if(current())setEntries([]);}
  finally{if(current()){lock.current=false;setBusy(false);}}
 };
 const confirmZone=async(identity:string,current:()=>boolean)=>{
  if(await readNativeSpecialistCalendarOwner(session,current)!==identity)throw Error("WORKSPACE_CONTEXT_CHANGED");
  const p=await nativeReadSchedulePolicy(session,identity,current);
  if((p?.timezone??"UTC")!==zone||!schedulePolicySame(p,policy))throw new ScheduleConflict();
  return policy;
 };
 const savePolicy=async(draft:SchedulePolicy)=>{
  if(lock.current||!owner||stale)return;const identity=owner,current=scoped();lock.current=true;setBusy(true);setError("");setMessage("");
  try{
   if(await readNativeSpecialistCalendarOwner(session,current)!==identity)throw Error("WORKSPACE_CONTEXT_CHANGED");
   let acknowledgement=false;
   const mutation=conditionalSchedulePolicyRequest(policy,draft);
   try{const res=await nativeScheduleRequest(session,mutation.path,identity,current,{method:mutation.method,headers:{"Content-Type":"application/json"},body:JSON.stringify(mutation.body)});acknowledgement=scheduleMutationAcknowledged(res);}catch(cause){if(scheduleMutationDefinitive(cause))throw cause;}
   const actual=await nativeReadSchedulePolicy(session,identity,current);
   if(!actual||!sameSchedulePolicy(actual,draft))throw Error("Сохранение не подтверждено повторным чтением.");
   const target=calendarMonth(actual.timezone),snapshot=await readEntries(session,identity,current,calendarMonthRange(target,actual.timezone));
   if(await readNativeSpecialistCalendarOwner(session,current)!==identity)throw Error("WORKSPACE_CONTEXT_CHANGED");
   if(!schedulePolicySame(await nativeReadSchedulePolicy(session,identity,current),actual))throw new ScheduleConflict();
   if(current()){setStale(false);monthRef.current=target;setPolicy(actual);setMonth(target);setEntries(snapshot);setForm(false);setEditing(null);setRemoveEntry(null);setMessage(acknowledgement?"Политика сохранена и проверена.":"Точная политика действует; исходный ответ не подтверждён.");}
  }catch(cause){fail(cause,current);}finally{if(current()){lock.current=false;setBusy(false);}}
 };
 const mutate=async(remove:CalendarEntry|null=null)=>{
  if(lock.current||!owner||stale)return;const identity=owner,current=scoped(),original=remove??editing;
  lock.current=true;setBusy(true);setError("");setMessage("");
  try{
   const chosen=original?.offer_id??offer;if(!validCalendarUUID(chosen)||original&&!original.editable)throw Error("Выберите услугу или доступный слот.");
   const from=remove?remove.starts_at:calendarLocalISO(start,zone),until=remove?remove.ends_at:calendarLocalISO(end,zone);
   if(!remove&&(!(Date.parse(until)>Date.parse(from))||Date.parse(from)<=Date.now()+900000||Date.parse(until)-Date.parse(from)>14400000))throw Error("Выберите будущее время и длительность до четырёх часов.");
   if(editing&&!remove&&Date.parse(from)===Date.parse(editing.starts_at)&&Date.parse(until)===Date.parse(editing.ends_at)){setForm(false);setEditing(null);return;}
   const expected=await confirmZone(identity,current);
   let acknowledgement=false;
   const mutation=conditionalScheduleSlotRequest(expected,chosen,from,until,original??undefined,!!remove);
   try{const res=await nativeScheduleRequest(session,mutation.path,identity,current,{method:mutation.method,headers:{"Content-Type":"application/json"},body:JSON.stringify(mutation.body)});acknowledgement=original?scheduleMutationAcknowledged(res):await scheduleCreateMutationAcknowledged(res);}
   catch(cause){if(scheduleMutationDefinitive(cause))throw cause;}
   const old=original?await readEntries(session,identity,current,calendarExactRange(original.starts_at)):[],oldRow=old.find(x=>x.slot_id===original?.slot_id);
   if(remove){if(oldRow)throw Error("Слот занят или имеет историю. Удаление не подтверждено.");}
   else{
    const found=original&&Date.parse(original.starts_at)===Date.parse(from)?old:await readEntries(session,identity,current,calendarExactRange(from)),actual=exactCurrentSlot(found,chosen,from,until);
    if(!actual?.slot_created_at||actual.slot_created_at===original?.slot_created_at||(oldRow&&oldRow.slot_id!==actual.slot_id))throw Error("Изменение не подтверждено. Проверьте расписание перед повтором.");
   }
   const target=remove?month:calendarDay(from,zone).slice(0,7),snapshot=await readEntries(session,identity,current,calendarMonthRange(target,zone));
   await confirmZone(identity,current);
   if(current()){monthRef.current=target;setMonth(target);setEntries(snapshot);setForm(false);setEditing(null);setRemoveEntry(null);setMessage(acknowledgement?"Текущее расписание проверено.":remove?"Слот отсутствует в текущем расписании; исходный ответ не подтверждён.":"Точный слот существует в текущем расписании; исходный ответ не подтверждён.");}
  }catch(cause){fail(cause,current);}finally{if(current()){lock.current=false;setBusy(false);}}
 };
 const slots=entries.filter(e=>!e.booking_id&&e.editable&&e.offer_id&&e.slot_created_at);
 return <View style={{gap:8}}>
  <Pressable accessibilityRole="button" style={button} onPress={()=>{if(open){opened.current=false;epoch.current++;reset(true);setOpen(false);}else{opened.current=true;setOpen(true);void load();}}}><Text>{open?"Закрыть доступность специалиста":"Для специалистов: рабочее время и доступность"}</Text></Pressable>
  {open&&<>
   {error&&<Text accessibilityRole="alert">{error}</Text>}{message&&<Text accessibilityLiveRegion="polite">{message}</Text>}
   {owner&&<>
    <Text>Часовой пояс рабочего календаря: {zone}. Без сохранённой политики используется UTC.</Text>
    <NativePolicyEditor policy={policy} disabled={busy||stale} onSave={draft=>void savePolicy(draft)}/>
    <TextInput accessibilityLabel="Месяц доступности" value={month} onChangeText={value=>{monthRef.current=value;setMonth(value);}} maxLength={7} editable={!busy} style={input}/>
    <Pressable accessibilityRole="button" disabled={busy} style={button} onPress={()=>void load(month)}><Text>Обновить свободное время</Text></Pressable>
    <Pressable accessibilityRole="button" disabled={busy||stale||!offers.length} style={button} onPress={()=>{setEditing(null);setRemoveEntry(null);setOffer(offers[0]?.id??"");setStart("");setEnd("");setForm(true);}}><Text>Добавить свободное время</Text></Pressable>
    {form&&<>
     {!editing&&offers.map(o=><Pressable accessibilityRole="radio" accessibilityState={{checked:offer===o.id}} key={o.id} style={button} disabled={busy} onPress={()=>setOffer(o.id)}><Text>{o.topic_id} {offer===o.id?"✓":""}</Text></Pressable>)}
     <Text>Местные начало и окончание ({zone}): ГГГГ-ММ-ДДTЧЧ:ММ</Text>
     <TextInput accessibilityLabel="Начало свободного времени" value={start} onChangeText={setStart} editable={!busy} style={input}/>
     <TextInput accessibilityLabel="Окончание свободного времени" value={end} onChangeText={setEnd} editable={!busy} style={input}/>
     <Pressable accessibilityRole="button" disabled={busy} style={button} onPress={()=>void mutate()}><Text>Сохранить свободное время</Text></Pressable>
     <Pressable accessibilityRole="button" disabled={busy} style={button} onPress={()=>{setForm(false);setEditing(null);}}><Text>Отмена</Text></Pressable>
    </>}
    {slots.map(entry=><View key={entry.slot_id} style={{gap:4}}><Text>{calendarDateLabel(entry.starts_at,zone)} · {entry.availability==="BOOKABLE"?"Доступно для записи":"Недоступно по текущей политике"}</Text>
     <Pressable accessibilityRole="button" disabled={busy} style={button} onPress={()=>{setEditing(entry);setRemoveEntry(null);setStart(calendarLocalDateTime(entry.starts_at,zone));setEnd(calendarLocalDateTime(entry.ends_at,zone));setForm(true);}}><Text>Изменить свободное время</Text></Pressable>
     <Pressable accessibilityRole="button" disabled={busy} style={button} onPress={()=>{setForm(false);setEditing(null);setRemoveEntry(entry);}}><Text>Удалить свободное время</Text></Pressable>
     {removeEntry?.slot_id===entry.slot_id&&<><Text>Подтвердите удаление свободного слота.</Text><Pressable accessibilityRole="button" disabled={busy} style={button} onPress={()=>void mutate(entry)}><Text>Подтвердить удаление</Text></Pressable></>}
    </View>)}
    {entries.filter(e=>!e.editable||!e.slot_created_at).map((e,i)=><Text key={e.slot_id+":"+String(e.booking_id??i)}>{calendarDateLabel(e.starts_at,zone)} · время с историей или закрыто</Text>)}
   </>}
  </>}
 </View>;
}
