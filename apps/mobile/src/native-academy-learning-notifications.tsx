import React,{useEffect,useRef,useState} from "react";
import {AppState,Pressable,Text,View} from "react-native";
import {academyPreferenceLabels,academyLearningNoticeLabels,readAcademyNoticePreferences,saveAcademyNoticePreferences,readAcademyLearningNoticePage,refreshAcademyLearningNoticePageAfterPreferenceSave,normalizeAcademyNoticePreferences,type AcademyNoticePreferences,type AcademyLearningNoticePage} from "../../../packages/contracts/src/academy-learning-notices.ts";
import {nativeAcademyNoticeRequest} from "./native-academy-notices.ts";
import type {PersonalSession} from "./client-personal-session.ts";
export default function NativeAcademyLearningNotifications({baseURL,sessionCookie}:PersonalSession){
 const [prefs,setPrefs]=useState<AcademyNoticePreferences|null>(null),[page,setPage]=useState<AcademyLearningNoticePage|null>(null),[busy,setBusy]=useState(false),[error,setError]=useState(""),[status,setStatus]=useState("");
 const owner=useRef<string|undefined>(undefined),active=useRef<AbortController|null>(null),path=useRef<string[]>([""]);const scope=baseURL+"|"+(sessionCookie??""),latest=useRef(scope);latest.current=scope;
 useEffect(()=>{const reset=()=>{active.current?.abort();active.current=null;owner.current=undefined;path.current=[""];setPrefs(null);setPage(null);setBusy(false);setError("");setStatus("");};reset();const sub=AppState.addEventListener("change",reset);return()=>{sub.remove();active.current?.abort();active.current=null;};},[scope]);
 async function load(kind:"prefs"|"save"|"history"){
  if(active.current||AppState.currentState!=="active")return;
  const expected=owner.current,draft=prefs,wasOpen=page!==null;const ctrl=new AbortController();active.current=ctrl;setBusy(true);setError("");setStatus("");setPage(null);
  const current=()=>active.current===ctrl&&!ctrl.signal.aborted&&latest.current===scope&&AppState.currentState==="active";
  const timer=setTimeout(()=>ctrl.abort(),10000);
  try{const request=nativeAcademyNoticeRequest({baseURL,sessionCookie},current,fetch,ctrl.signal);
   if(kind==="prefs"){const r=await readAcademyNoticePreferences(request,expected);if(current()){owner.current=r.identity;setPrefs(r.preferences);}}
   else if(kind==="save"&&draft&&expected){const r=await saveAcademyNoticePreferences(request,expected,draft);const history=wasOpen&&current()?await refreshAcademyLearningNoticePageAfterPreferenceSave(request,r):undefined;if(current()){owner.current=r.identity;setPrefs(r.preferences);setStatus("Настройки уведомлений сохранены.");if(wasOpen){path.current=[""];setPage(history??null);if(history===null)setError("История уведомлений временно недоступна.");}}}
   else if(kind==="history"){const r=await readAcademyLearningNoticePage(request,path.current.at(-1)??"",expected);if(current()){owner.current=r.identity_id;setPage(r);}}
  }catch{if(active.current===ctrl&&latest.current===scope){setPrefs(null);setPage(null);owner.current=undefined;path.current=[""];setStatus("");setError("Не удалось подтвердить уведомления текущего аккаунта. Повторите проверку.");}}
  finally{clearTimeout(timer);if(active.current===ctrl){active.current=null;setBusy(false);ctrl.abort();}}
 }
 return <View style={{gap:8}} accessibilityLabel="Уведомления об обучении"><Text>Уведомления создаются для выбранных категорий. Внешняя доставка не настроена.</Text>
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load("prefs")}><Text>Настроить уведомления</Text></Pressable>
  {prefs&&<View style={{gap:8}}>{(Object.keys(academyPreferenceLabels) as (keyof AcademyNoticePreferences)[]).map(field=><Pressable key={field} accessibilityRole="checkbox" accessibilityState={{checked:prefs[field],disabled:busy||field!=="enabled"&&!prefs.enabled}} disabled={busy||field!=="enabled"&&!prefs.enabled} onPress={()=>setPrefs(prev=>prev?normalizeAcademyNoticePreferences({...prev,[field]:!prev[field]}):prev)}><Text>{prefs[field]?"☑":"☐"} {academyPreferenceLabels[field]}</Text></Pressable>)}<Pressable accessibilityRole="button" disabled={busy} onPress={()=>void load("save")}><Text>Сохранить согласия</Text></Pressable></View>}
  <Pressable accessibilityRole="button" disabled={busy} onPress={()=>{path.current=[""];void load("history")}}><Text>Проверить уведомления об обучении</Text></Pressable>
  {status&&<Text accessibilityRole="summary">{status}</Text>}{error&&<Text accessibilityRole="alert">{error}</Text>}
  {page&&<View style={{gap:8}}>{!page.enabled?<Text>Уведомления об обучении отключены.</Text>:page.items.length===0?<Text>В выбранных категориях уведомлений пока нет.</Text>:page.items.map(item=><View key={item.id}><Text>{academyLearningNoticeLabels[item.purpose]}</Text><Text>{item.course_title} · {new Date(item.created_at).toLocaleString("ru-RU")}</Text><Text>Уведомление создано. Внешняя доставка не настроена.</Text></View>)}
   <Pressable accessibilityRole="button" disabled={busy||path.current.length<2} onPress={()=>{path.current.pop();void load("history")}}><Text>Предыдущая страница уведомлений</Text></Pressable><Pressable accessibilityRole="button" disabled={busy||!page.next_cursor} onPress={()=>{if(page.next_cursor){path.current.push(page.next_cursor);void load("history")}}}><Text>Следующая страница уведомлений</Text></Pressable>
  </View>}
 </View>;
}
