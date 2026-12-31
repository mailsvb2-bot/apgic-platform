import React from "react";
import {Text,TextInput,View} from "react-native";
import {validSpecificWaitlistDuration,type SpecificWaitlistDuration} from "../../../packages/contracts/src/client-waitlist.ts";
export default function WaitlistDurationFields({duration,onChange,disabled,label}:{duration:SpecificWaitlistDuration;onChange:(value:SpecificWaitlistDuration)=>void;disabled:boolean;label:string}){
 const fields=[["days","Дней"],["hours","Часов"],["minutes","Минут"]] as const;
 return <View style={{gap:4}}><Text>{label}</Text>{fields.map(([key,title])=><View key={key}><Text>{title}</Text><TextInput accessibilityLabel={label+": "+title.toLowerCase()} keyboardType="number-pad" editable={!disabled} value={duration[key]} onChangeText={value=>onChange({...duration,[key]:value})} style={{padding:8,borderWidth:1,borderRadius:6}}/></View>)}<Text>Положительный срок до 90 дней.</Text>{!validSpecificWaitlistDuration(duration)&&<Text accessibilityLiveRegion="polite">Укажите ненулевой срок целыми числами, не более 90 дней.</Text>}</View>;
}
