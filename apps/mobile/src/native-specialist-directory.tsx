import React, {useLayoutEffect, useRef, useState} from "react";
import {ExactHoldUnconfirmed,type ExactHoldSelection,exactHoldSelection} from "../../../packages/contracts/src/exact-slot-hold.ts";
import {canonicalAPGICOrigin} from "./mobile-deep-link-client.ts";
import {AppState, Linking, Pressable, StyleSheet, Text, View} from "react-native";
import WaitlistDurationFields from "./waitlist-duration-fields.tsx";
import NativeConsultationCheckout from "./native-consultation-checkout.tsx";
import {confirmedSpecialistTopics,selectConfirmedSpecialistTopic,PUBLIC_SPECIALIST_TOPIC_LABELS,PUBLIC_SPECIALIST_MAX_OFFSET,PUBLIC_SPECIALIST_PAGE_SIZE} from "../../../packages/contracts/src/public-marketplace.ts";
import {createConsultationViewAuthority} from "../../../packages/contracts/src/consultation-access.ts";
import {readPersonalSessionJSON} from "./client-personal-session.ts";
import {defaultSpecificWaitlistDuration,validSpecificWaitlistDuration,specificWaitlistPreference,saveWaitlistPreference,type SpecificWaitlistDuration,type Hold} from "../../../packages/contracts/src/client-waitlist.ts";
import {
 reserveNativePublicSlot,
 fetchNativePublicSpecialist,
 fetchNativePublicOffers,
 fetchNativeSpecialistDirectory,
 specialistBookingHandoffURL,
 type PublicSpecialist,
} from "./mobile-specialist-directory.ts";
import type {PublicBookableOfferList} from "../../../packages/contracts/src/generated/apgic-v1.ts";

const topicNames: Record<string,string> = PUBLIC_SPECIALIST_TOPIC_LABELS;

export function NativeSpecialistDirectory({baseURL,topics,intentID,clientIdentityID,sessionCookie,onOpenConfirmed}:{baseURL:string;topics:readonly string[];intentID?:string;clientIdentityID?:string;sessionCookie?:string;onOpenConfirmed?:(focus:{identity:string;bookingID:string})=>void}) {
 const allowedTopics=confirmedSpecialistTopics(topics);
 const topicScope=JSON.stringify(allowedTopics);
 const [preferredTopic,setPreferredTopic]=useState("");
 const topic=selectConfirmedSpecialistTopic(allowedTopics,preferredTopic);
 const [profiles,setProfiles]=useState<PublicSpecialist[]>([]);
 const [offset,setOffset]=useState(0);
 const [refresh,setRefresh]=useState(0);
 const [hasMore,setHasMore]=useState(false);
 const [selected,setSelected]=useState<PublicSpecialist|null>(null);
 const [offers,setOffers]=useState<PublicBookableOfferList|null>(null);
 const [offersUnavailable,setOffersUnavailable]=useState(false);
 const [loading,setLoading]=useState(true);
 const [error,setError]=useState("");
 const [notice,setNotice]=useState("");
 const [operation,setOperation]=useState<"reservation"|"waitlist"|null>(null);
 const [hold,setHold]=useState<Hold|null>(null);
 const [pendingHold,setPendingHold]=useState<ExactHoldSelection|null>(null);
 const [waitlistDuration,setWaitlistDuration]=useState<SpecificWaitlistDuration>(defaultSpecificWaitlistDuration);
 const mutation=useRef(false);
 const waitCommand=useRef<ReturnType<typeof specificWaitlistPreference>|null>(null);
 const [waitAttempted,setWaitAttempted]=useState(false);
 const waitAuthority=useRef(createConsultationViewAuthority()).current;
 const waitInFlight=useRef(false);
 const authority=useRef(createConsultationViewAuthority()).current;
 const detailRequest=useRef<AbortController|null>(null);
 async function reserve(slotID?:string,offerID?:string){
  if(!intentID||!clientIdentityID||!selected||!offers||mutation.current||hold||AppState.currentState!=="active")return;
  const previous=pendingHold;
  if(!previous&&(!slotID||!offerID||!offers.offers.some(offer=>offer.id===offerID&&offer.topic_id===topic&&offer.slots.some(slot=>slot.slot_id===slotID))))return;
  const scope=authority.capture();
  const current=()=>scope()&&AppState.currentState==="active";
  if(previous&&(previous.owner!==clientIdentityID||previous.intent!==intentID))return;
  mutation.current=true;setOperation("reservation");setNotice("");
  try{
   const selection=previous??exactHoldSelection(clientIdentityID,intentID,slotID!,offerID!);
   setPendingHold(selection);
   const fresh=await reserveNativePublicSlot({baseURL,sessionCookie},selection.intent,selection.slot,selection.owner,selection.offer,current,fetch,previous!==null);
   if(current()){setPendingHold(null);setHold(fresh);}
  }catch(e){if(current()){if(!(e instanceof ExactHoldUnconfirmed))setPendingHold(null);setNotice(e instanceof Error?e.message:"Резерв недоступен.");}}
  finally{if(current()){mutation.current=false;setOperation(null);}}
 }
 async function joinWaitlist(){
  if(!intentID||!clientIdentityID||!selected||mutation.current||hold||pendingHold||AppState.currentState!=="active")return;
  mutation.current=true;waitInFlight.current=true;setOperation("waitlist");setNotice("");
  const scope=authority.capture(), waitScope=waitAuthority.capture();
  const current=()=>scope()&&waitScope();
  const specialistID=selected.id;
  try{
   const write=waitCommand.current===null;
   const preference=waitCommand.current??specificWaitlistPreference(intentID,specialistID,waitlistDuration);
   waitCommand.current=preference;setWaitAttempted(true);
   await saveWaitlistPreference(async(path,method="GET",body)=>{
    const response=await readPersonalSessionJSON({baseURL,sessionCookie},path,{
     method,headers:{"Content-Type":"application/json","X-Waitlist-Identity":clientIdentityID},
     ...(body===undefined?{}:{body:JSON.stringify(body)}),
    },current);
    if(!response.ok)throw Object.assign(new Error("Лист ожидания недоступен."),{status:response.status});
    return response.value;
   },preference,current,clientIdentityID,write);
   if(current())setNotice("Текущий запрос подтверждён. Проверяйте подходящее время в личном кабинете.");
  }catch(e){if(current())setNotice("Сохранение не подтверждено. Проверьте текущий запрос, не отправляя его повторно.");}
  finally{if(current()){mutation.current=false;waitInFlight.current=false;setOperation(null);}}
 }
 useLayoutEffect(()=>{setOffset(0);},[baseURL,topic,topicScope,intentID,clientIdentityID,sessionCookie]);
 useLayoutEffect(()=>{
  authority.invalidate();mutation.current=false;setOperation(null);waitAuthority.invalidate();waitInFlight.current=false;waitCommand.current=null;setWaitAttempted(false);
  let active=true;
  const controller=new AbortController();
  setProfiles([]);setHasMore(false);setSelected(null);setOffers(null);setHold(null);setPendingHold(null);setWaitlistDuration(defaultSpecificWaitlistDuration);setLoading(true);setError("");setNotice("");setOffersUnavailable(false);
  if(!topic){setLoading(false);return ()=>{active=false;controller.abort();authority.invalidate();detailRequest.current?.abort();};}
  void fetchNativeSpecialistDirectory(baseURL,topic,controller.signal,offset)
   .then(payload=>{if(active){setProfiles(payload.profiles);setHasMore(payload.has_more);setLoading(false);}})
   .catch(()=>{if(active){setError("Каталог временно недоступен или тема пока не поддерживается.");setLoading(false);}});
  return ()=>{active=false;controller.abort();authority.invalidate();detailRequest.current?.abort();};
 },[authority,baseURL,topic,topicScope,intentID,clientIdentityID,sessionCookie,offset,refresh]);
 useLayoutEffect(()=>{
  const sub=AppState.addEventListener("change",state=>{
   if(state!=="active"&&operation==="reservation"){authority.invalidate();mutation.current=false;setOperation(null);setNotice("Резерв ещё не подтверждён. Проверьте его без повторной записи.");}
   if(state!=="active"&&waitInFlight.current){waitAuthority.invalidate();waitInFlight.current=false;mutation.current=false;setOperation(null);setNotice("");}
  });
  return ()=>sub.remove();
 },[waitAuthority,authority,operation]);
 async function select(p:PublicSpecialist) {
  if(mutation.current||hold||pendingHold)return;
  authority.invalidate();detailRequest.current?.abort();
  const current=authority.capture();const controller=new AbortController();detailRequest.current=controller;
  // Never trust a cached search card to remain published after review/revocation.
  setError("");setNotice("");setSelected(null);setOffers(null);setOffersUnavailable(false);setWaitlistDuration(defaultSpecificWaitlistDuration);waitCommand.current=null;setWaitAttempted(false);
  try {
   const fresh=await fetchNativePublicSpecialist(baseURL,p.id,controller.signal);
   if(!current())return;
   if(!fresh||!fresh.published_topics.includes(topic)){setNotice("Анкета больше не опубликована по этой теме. Обновите каталог.");return;}
   setSelected(fresh);
   try{
    const available=await fetchNativePublicOffers(baseURL,fresh.id,controller.signal,fresh.published_topics);
    if(!current())return;
    if(!available){setSelected(null);setNotice("Публикация отозвана. Обновите каталог.");return;}
    setOffers({...available,offers:available.offers.filter(offer=>offer.topic_id===topic)});
   }catch{if(current())setOffersUnavailable(true);}
  }catch{if(current())setError("Не удалось проверить актуальность анкеты.");}
 }
 function switchTopic(value:string){
  if(mutation.current||hold||pendingHold||value===topic||!allowedTopics.includes(value))return;
  authority.invalidate();detailRequest.current?.abort();setOffset(0);setPreferredTopic(value);
 }
 function pageTo(value:number){
  if(mutation.current||hold||pendingHold||loading||value<0||value>PUBLIC_SPECIALIST_MAX_OFFSET)return;
  authority.invalidate();detailRequest.current?.abort();setOffset(value);
 }
 function reload(){if(!mutation.current&&!hold&&!pendingHold&&!loading){authority.invalidate();detailRequest.current?.abort();setRefresh(value=>value+1);}}
 function returnToDirectory(){
  if(mutation.current)return;
  authority.invalidate();detailRequest.current?.abort();
  setSelected(null);setOffers(null);setHold(null);setOffersUnavailable(false);
  setNotice("Если резерв ещё действует, он остаётся в личном кабинете до завершения или истечения срока.");
 }
 return <View style={styles.directory} accessibilityLabel="Проверенный каталог специалистов">
  <Text style={styles.title}>Проверенные специалисты</Text>
  <Text style={styles.note}>{topic?`Направление: ${topicNames[topic]??topic}.`:"Для подтверждённых тем проверенный каталог пока недоступен."} Отображаются только анкеты с действующей публикацией и допуском.</Text>
  {allowedTopics.length>1?<View accessibilityLabel="Подтверждённые направления запроса" style={styles.pagination}>
   {allowedTopics.map(value=><Pressable key={value} accessibilityRole="button" accessibilityState={{selected:value===topic,disabled:!!operation||!!hold||!!pendingHold}} disabled={!!operation||!!hold||!!pendingHold} onPress={()=>switchTopic(value)} style={[styles.topicChoice,value===topic&&styles.topicSelected]}>
    <Text>{topicNames[value]??value}</Text></Pressable>)}
  </View>:null}
  {loading?<Text accessibilityRole="alert">Загружаем специалистов…</Text>:null}
  {error?<View><Text accessibilityRole="alert">{error}</Text><Pressable accessibilityRole="button" disabled={!!operation||!!hold||!!pendingHold} onPress={reload}><Text style={styles.link}>Повторить загрузку</Text></Pressable></View>:null}
  {topic&&!loading&&!error&&profiles.length===0?<Text>{offset===0?"Опубликованных анкет по выбранной теме сейчас нет.":"На этой странице больше нет анкет. Вернитесь назад."}</Text>:null}
  {profiles.map(profile=><Pressable key={profile.id} accessibilityRole="button"
    accessibilityLabel={`Открыть анкету ${profile.display_name}`}
    style={styles.card} disabled={!!operation||!!hold||!!pendingHold} onPress={()=>void select(profile)}>
   <Text style={styles.name}>{profile.display_name}</Text>
   <Text>{profile.profession_code==="PSYCHOLOGIST"?"Психолог":profile.profession_code==="CAREER_COACH"?"Карьерный консультант":"Специалист"}</Text>
   {profile.headline?<Text>{profile.headline}</Text>:null}
   <Text>{profile.published_topics.map(topic=>topicNames[topic]??topic).join(", ")}</Text>
   <Text style={styles.link}>Посмотреть подтверждённую анкету</Text>
  </Pressable>)}
  {topic&&!loading?<View style={styles.pagination} accessibilityLabel="Страницы каталога">
   <Pressable accessibilityRole="button" disabled={offset===0||!!operation||!!hold||!!pendingHold} onPress={()=>pageTo(offset-PUBLIC_SPECIALIST_PAGE_SIZE)}><Text style={styles.link}>Назад</Text></Pressable>
   <Text accessibilityLiveRegion="polite">Страница {Math.floor(offset/PUBLIC_SPECIALIST_PAGE_SIZE)+1}</Text>
   <Pressable accessibilityRole="button" disabled={!hasMore||offset>=PUBLIC_SPECIALIST_MAX_OFFSET||!!operation||!!hold||!!pendingHold} onPress={()=>pageTo(offset+PUBLIC_SPECIALIST_PAGE_SIZE)}><Text style={styles.link}>Далее</Text></Pressable>
  </View>:null}
  {hasMore&&offset>=PUBLIC_SPECIALIST_MAX_OFFSET?<Text>Достигнут предел списка. Уточните запрос.</Text>:null}
  {notice?<Text accessibilityRole="alert">{notice}</Text>:null}
  {selected?<View style={styles.detail} accessibilityLabel="Выбранная анкета специалиста">
   <Text style={styles.name}>{selected.display_name}</Text>
   {selected.about?<Text>{selected.about}</Text>:null}
   {selected.experience_years>0?<Text>Заявленный опыт: {selected.experience_years} лет</Text>:null}
   {selected.verified_review_count>=5&&typeof selected.verified_rating==="number"?
    <Text>Подтверждённый рейтинг: {selected.verified_rating.toFixed(1)} / 5, оценок: {selected.verified_review_count}</Text>:
    <Text>Проверенный рейтинг пока не сформирован</Text>}
   {selected.limitations.length>0?<Text>Ограничения: {selected.limitations.join("; ")}</Text>:null}
   {offersUnavailable?<Text accessibilityRole="alert">Стоимость и доступность сейчас не подтверждены. Проверьте их при записи.</Text>:null}
   {offers && offers.offers.length===0?<Text>Сейчас нет доступных платных слотов.</Text>:null}
   {offers?.offers.map(offer=><View key={offer.id} style={styles.card}>
    <Text style={styles.name}>{topicNames[offer.topic_id]??offer.topic_id}</Text>
    <Text>{new Intl.NumberFormat("ru-RU").format(offer.price_minor/100)} ₽ / консультация</Text>
    {offer.slots.map(slot=><View key={slot.slot_id}><Text>
     {new Date(slot.starts_at).toLocaleString("ru-RU")} — {Math.round((new Date(slot.ends_at).getTime()-new Date(slot.starts_at).getTime())/60000)} минут
    </Text>{intentID&&clientIdentityID&&!hold?<Pressable accessibilityRole="button" disabled={!!operation||!!pendingHold} onPress={()=>void reserve(slot.slot_id,offer.id)}><Text style={styles.link}>{operation==="reservation"?"Проверяем резерв…":"Удержать время"}</Text></Pressable>:null}</View>)}
    <Pressable accessibilityRole="button" accessibilityLabel={`Выбрать услугу ${topicNames[offer.topic_id]??offer.topic_id}`}
      disabled={!!operation||!!hold||!!pendingHold} style={styles.action} onPress={()=>void Linking.openURL(specialistBookingHandoffURL(canonicalAPGICOrigin,selected.id,offer.id))}>
     <Text style={styles.actionText}>Выбрать эту услугу и перейти к записи</Text>
    </Pressable>
   </View>)}
   {pendingHold?<View accessibilityLabel="Не подтверждённый резерв"><Pressable accessibilityRole="button" disabled={!!operation} onPress={()=>void reserve()}><Text>Проверить резерв</Text></Pressable><Pressable accessibilityRole="button" disabled={!!operation} onPress={()=>{setPendingHold(null);setNotice("Проверьте резерв в личном кабинете. Повторный запрос не отправлен.");}}><Text>Закрыть проверку</Text></Pressable></View>:null}
   {hold?<><NativeConsultationCheckout key={hold.id} baseURL={baseURL} hold={hold} sessionCookie={sessionCookie} onConfirmed={onOpenConfirmed&&clientIdentityID?()=>onOpenConfirmed({identity:clientIdentityID,bookingID:hold.booking_id}):undefined}/><Pressable accessibilityRole="button" onPress={returnToDirectory}><Text>Вернуться к списку (резерв остаётся до истечения срока)</Text></Pressable></>:null}
   {intentID&&clientIdentityID?<View accessibilityLabel="Срок ожидания" style={{gap:6}}>
    <WaitlistDurationFields label="Срок ожидания" duration={waitlistDuration} disabled={!!operation||!!hold||!!pendingHold} onChange={value=>{waitCommand.current=null;setWaitAttempted(false);setNotice("");setWaitlistDuration(value);}}/>
    <Pressable accessibilityRole="button" disabled={!!operation||!!hold||!!pendingHold||!validSpecificWaitlistDuration(waitlistDuration)} style={styles.action} onPress={()=>void joinWaitlist()}><Text style={styles.actionText}>{operation==="waitlist"?"Сохраняем…":waitAttempted?"Проверить запрос":"В лист ожидания"}</Text></Pressable></View>:null}
   <Text style={styles.note}>Цены и свободное время берутся из действующих предложений. Просмотр анкеты не резервирует слот и не создаёт оплату.</Text>
   {!offers || offers.offers.length===0?<Pressable accessibilityRole="button" accessibilityLabel="Описать запрос к выбранному специалисту"
     disabled={!!operation||!!hold||!!pendingHold} style={styles.action} onPress={()=>void Linking.openURL(specialistBookingHandoffURL(canonicalAPGICOrigin,selected.id))}>
    <Text style={styles.actionText}>Уточнить запрос и проверить запись</Text>
   </Pressable>:null}
  </View>:null}
 </View>;
}
const styles=StyleSheet.create({
 topicChoice:{borderWidth:1,borderColor:"#a4c2af",padding:10,borderRadius:8},
 topicSelected:{backgroundColor:"#c5daca",borderColor:"#245b39"},
 pagination:{flexDirection:"row",alignItems:"center",justifyContent:"space-between",gap:6,flexWrap:"wrap"},
 directory:{padding:12,gap:12,borderWidth:1,borderColor:"#a4c2af",borderRadius:16,marginTop:15,backgroundColor:"#f1f8f2"},
 title:{fontSize:18,fontWeight:"700",color:"#173d2e"},
 note:{fontSize:13,color:"#365c46"},
 card:{borderWidth:1,borderColor:"#c5daca",padding:12,borderRadius:12,backgroundColor:"white",gap:6},
 name:{fontSize:16,fontWeight:"700",color:"#163c2b"},
 link:{fontSize:13,color:"#245b39",fontWeight:"600"},
 detail:{gap:10,borderTopWidth:1,borderTopColor:"#a4c2af",paddingTop:12},
 action:{borderRadius:12,backgroundColor:"#163f31",padding:13,alignItems:"center"},
 actionText:{fontWeight:"700",color:"white"},
});
