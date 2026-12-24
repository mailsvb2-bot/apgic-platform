import React,{useLayoutEffect,useRef,useState} from "react";
import {Pressable,Text,TextInput,View} from "react-native";
import {listAuthorizedWorkspaces} from "./mobile-workspace-client.ts";
import {rescheduleJSON,validRescheduleUUID,type RescheduleSession} from "./booking-reschedule-client.ts";
import NativeReschedulePanel from "./native-reschedule-panel.tsx";
type Entry={booking_id:string;booking_state:string;starts_at:string;ends_at:string};
function currentMonth(){const d=new Date();return `${d.getFullYear()}-${String(d.getMonth()+1).padStart(2,"0")}`;}
function range(month:string){if(!/^20\d{2}-(0[1-9]|1[0-2])$/.test(month))throw Error("Укажите месяц ГГГГ-ММ.");const [y,m]=month.split("-").map(Number);return new URLSearchParams({from:new Date(y,m-1,1).toISOString(),until:new Date(y,m,1).toISOString()}).toString();}
const button={padding:12,borderWidth:1,borderRadius:8,minHeight:48};
export default function NativeSpecialistReschedules(session:RescheduleSession){
 const [open,setOpen]=useState(false),[month,setMonth]=useState(currentMonth),[entries,setEntries]=useState<Entry[]>([]),[error,setError]=useState(""),[busy,setBusy]=useState(false);
 const epoch=useRef(0);
 useLayoutEffect(()=>{epoch.current++;setEntries([]);setOpen(false);setError("");setBusy(false);return()=>{epoch.current++;};},[session.baseURL,session.sessionCookie]);
 const load=async(m:string,preserve=false)=>{
  const e=++epoch.current,current=()=>e===epoch.current;if(!preserve)setEntries([]);setError("");setBusy(true);
  try{
   const workspaces=await listAuthorizedWorkspaces(session);if(!current())return;
   if(!workspaces.some(w=>w.kind==="SPECIALIST"))throw Error("Требуется подтверждённый кабинет специалиста.");
   const result=await rescheduleJSON(session,"/v1/specialist/workspace?"+range(m),{},current) as {entries?:unknown};
   if(!Array.isArray(result?.entries))throw Error("Список записей недоступен.");
   const values=result.entries.filter(x=>x?.booking_state==="CONFIRMED");
   if(!values.every(x=>validRescheduleUUID(x.booking_id)&&Number.isFinite(Date.parse(x.starts_at))&&Number.isFinite(Date.parse(x.ends_at))&&Date.parse(x.ends_at)>Date.parse(x.starts_at)))throw Error("Некорректный список записей.");
   if(current())setEntries(values);
  }catch(cause){if(current()){setEntries([]);setError(cause instanceof Error?cause.message:"Не удалось загрузить календарь.");}}
  finally{if(current())setBusy(false);}
 };
 return <View style={{gap:8}}>
  <Pressable accessibilityRole="button" style={button} onPress={()=>{if(open){epoch.current++;setEntries([]);setOpen(false);setBusy(false);}else{setOpen(true);void load(month);}}}><Text>{open?"Закрыть календарь консультаций":"Для специалистов: перенос консультаций"}</Text></Pressable>
  {open&&<>
   <TextInput accessibilityLabel="Месяц консультаций" value={month} onChangeText={setMonth} maxLength={7} style={{padding:12,borderWidth:1,borderRadius:8}}/>
   <Pressable accessibilityRole="button" disabled={busy} style={button} onPress={()=>void load(month)}><Text>Показать записи</Text></Pressable>
   {error&&<Text accessibilityRole="alert">{error}</Text>}
   {entries.map(entry=><View key={entry.booking_id}><Text>{new Date(entry.starts_at).toLocaleString("ru-RU")}</Text>
    <NativeReschedulePanel {...session} bookingID={entry.booking_id} startsAt={entry.starts_at} endsAt={entry.ends_at} onUnavailable={()=>void load(month,true)} onChanged={appointment=>{const d=new Date(appointment.starts_at);const m=`${d.getFullYear()}-${String(d.getMonth()+1).padStart(2,"0")}`;setMonth(m);void load(m);}} onSessionLost={()=>{epoch.current++;setEntries([]);setBusy(false);setError("Сессия истекла.");}}/>
   </View>)}
  </>}
 </View>;
}
