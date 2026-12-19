import json, math, base64, struct, hashlib, os
OUT=os.path.dirname(os.path.abspath(__file__))
# Skeleton: name, parent, local translation (m, Y-up), segment length to child for mesh box
# Adult proportions ~1.75m
BONES=[
 ("hips",None,(0,0.90,0)),
 ("spine","hips",(0,0.16,0)),
 ("chest","spine",(0,0.20,0)),
 ("neck","chest",(0,0.18,0)),
 ("head","neck",(0,0.10,0)),
 ("upperArm_L","chest",(0.21,0.16,0)),
 ("forearm_L","upperArm_L",(0.28,0,0)),
 ("hand_L","forearm_L",(0.26,0,0)),
 ("upperArm_R","chest",(-0.21,0.16,0)),
 ("forearm_R","upperArm_R",(-0.28,0,0)),
 ("hand_R","forearm_R",(-0.26,0,0)),
 ("thigh_L","hips",(0.10,-0.04,0)),
 ("shin_L","thigh_L",(0,-0.43,0)),
 ("foot_L","shin_L",(0,-0.43,0)),
 ("toe_L","foot_L",(0,-0.04,0.16)),
 ("thigh_R","hips",(-0.10,-0.04,0)),
 ("shin_R","thigh_R",(0,-0.43,0)),
 ("foot_R","shin_R",(0,-0.43,0)),
 ("toe_R","foot_R",(0,-0.04,0.16)),
]
IDX={b[0]:i for i,b in enumerate(BONES)}
WORLD={}
for n,p,t in BONES:
    WORLD[n]=tuple((WORLD[p][i] if p else 0)+t[i] for i in range(3))
HEIGHT=WORLD["head"][1]+0.21
SEG=[ # bone, end point world, half-thickness
 ("hips",WORLD["spine"],0.09),("spine",WORLD["chest"],0.10),("chest",WORLD["neck"],0.11),
 ("neck",(WORLD["head"][0],WORLD["head"][1]+0.22,0),0.09),
 ("upperArm_L",WORLD["forearm_L"],0.045),("forearm_L",WORLD["hand_L"],0.04),
 ("upperArm_R",WORLD["forearm_R"],0.045),("forearm_R",WORLD["hand_R"],0.04),
 ("thigh_L",WORLD["shin_L"],0.07),("shin_L",WORLD["foot_L"],0.05),("foot_L",WORLD["toe_L"],0.035),
 ("thigh_R",WORLD["shin_R"],0.07),("shin_R",WORLD["foot_R"],0.05),("foot_R",WORLD["toe_R"],0.035),
]
def quat_x(deg):
    r=math.radians(deg)/2; return (math.sin(r),0,0,math.cos(r))
def quat_z(deg):
    r=math.radians(deg)/2; return (0,0,math.sin(r),math.cos(r))
# Clips: name, duration s, {bone:[(t,degX)]} hip=thigh, knee=shin, ankle=foot
CLIPS={
 "run":(0.8,{"thigh_R":[(0,-35),(0.2,40),(0.4,-35),(0.6,40),(0.8,-35)],
             "thigh_L":[(0,40),(0.2,-35),(0.4,40),(0.6,-35),(0.8,40)],
             "shin_R":[(0,20),(0.2,90),(0.4,20),(0.6,90),(0.8,20)],
             "shin_L":[(0,90),(0.2,20),(0.4,90),(0.6,20),(0.8,90)],
             "foot_R":[(0,-10),(0.4,15),(0.8,-10)],"foot_L":[(0,15),(0.4,-10),(0.8,15)],
             "hips":[(0,5),(0.4,8),(0.8,5)],"spine":[(0,8),(0.8,8)]}),
 "plant":(0.5,{"thigh_L":[(0,25),(0.5,12)],"shin_L":[(0,35),(0.5,18)],
               "foot_L":[(0,-20),(0.5,0)],"thigh_R":[(0,-20),(0.5,-38)],
               "shin_R":[(0,60),(0.5,95)],"foot_R":[(0,10),(0.5,25)],
               "hips":[(0,6),(0.5,10)],"spine":[(0,10),(0.5,14)]}),
 "kick":(1.0,{"thigh_R":[(0,-38),(0.35,55),(0.55,75),(1.0,20)],
              "shin_R":[(0,95),(0.35,15),(0.55,5),(1.0,35)],
              "foot_R":[(0,25),(0.35,-5),(0.55,-15),(1.0,0)],
              "thigh_L":[(0,12),(0.55,8),(1.0,10)],"shin_L":[(0,18),(0.55,14),(1.0,16)],
              "foot_L":[(0,0),(1.0,0)],"hips":[(0,10),(0.55,16),(1.0,8)],
              "spine":[(0,14),(0.55,20),(1.0,10)]}),
}
class Buf:
    def __init__(self): self.data=bytearray(); self.views=[]; self.accs=[]
    def add(self,raw,target=None):
        while len(self.data)%4: self.data.append(0)
        off=len(self.data); self.data+=raw
        v={"buffer":0,"byteOffset":off,"byteLength":len(raw)}
        if target: v["target"]=target
        self.views.append(v); return len(self.views)-1
    def acc(self,vals,comp,typ,target=None,minmax=False):
        fmt={5126:'f',5123:'H',5121:'B'}[comp]
        flat=[]
        for v in vals: flat.extend(v if isinstance(v,tuple) else (v,))
        raw=struct.pack('<%d%s'%(len(flat),fmt),*flat)
        a={"bufferView":self.add(raw,target),"componentType":comp,"count":len(vals),"type":typ}
        if minmax:
            if isinstance(vals[0],tuple):
                a["min"]=[min(v[i] for v in vals) for i in range(len(vals[0]))]
                a["max"]=[max(v[i] for v in vals) for i in range(len(vals[0]))]
            else:
                a["min"]=[min(vals)]; a["max"]=[max(vals)]
        self.accs.append(a); return len(self.accs)-1
def box_verts(a,b,h):
    # axis-aligned-ish box between points a,b (bind pose), 8 corners, 12 tris
    import itertools
    d=[b[i]-a[i] for i in range(3)]
    # pick perpendiculars
    up=(0,0,1) if abs(d[2])<0.9*max(1e-6,math.sqrt(sum(x*x for x in d))) else (1,0,0)
    def cross(u,v): return (u[1]*v[2]-u[2]*v[1],u[2]*v[0]-u[0]*v[2],u[0]*v[1]-u[1]*v[0])
    def norm(u):
        l=math.sqrt(sum(x*x for x in u)) or 1; return tuple(x/l for x in u)
    u=norm(cross(d,up)); v=norm(cross(d,u))
    corners=[]
    for p in (a,b):
        for s1,s2 in [(1,1),(1,-1),(-1,-1),(-1,1)]:
            corners.append(tuple(p[i]+h*(s1*u[i]+s2*v[i]) for i in range(3)))
    tris=[(0,1,2),(0,2,3),(4,6,5),(4,7,6),(0,4,5),(0,5,1),(1,5,6),(1,6,2),(2,6,7),(2,7,3),(3,7,4),(3,4,0)]
    return corners,tris
def make_actor(fname,color,scale=1.0):
    buf=Buf(); pos=[]; joints=[]; weights=[]; indices=[]
    for bone,end,h in SEG:
        a=WORLD[bone]; corners,tris=box_verts(a,end,h)
        base=len(pos)
        for c in corners:
            pos.append(tuple(x*scale for x in c)); joints.append((IDX[bone],0,0,0)); weights.append((1.0,0,0,0))
        for t in tris: indices.extend([base+x for x in t])
    # head sphere-ish box already via neck seg; add ball handled separately
    p_acc=buf.acc(pos,5126,"VEC3",34962,True)
    j_acc=buf.acc(joints,5121,"VEC4",34962)
    w_acc=buf.acc(weights,5126,"VEC4",34962)
    i_acc=buf.acc(indices,5123,"SCALAR",34963)
    ibm=[]
    for n,p,t in BONES:
        w=WORLD[n]
        ibm.append((1,0,0,0, 0,1,0,0, 0,0,1,0, -w[0]*scale,-w[1]*scale,-w[2]*scale,1))
    ibm_acc=buf.acc(ibm,5126,"MAT4")
    nodes=[]
    for n,p,t in BONES:
        node={"name":n,"translation":[x*scale for x in t]}
        kids=[b[0] for b in BONES if b[1]==n]
        if kids: node["children"]=[IDX[k] for k in kids]
        nodes.append(node)
    mesh_node=len(nodes); nodes.append({"name":"body","mesh":0,"skin":0})
    anims=[]
    for cname,(dur,channels) in CLIPS.items():
        samplers=[]; chans=[]
        for bone,keys in channels.items():
            t_acc=buf.acc([k[0] for k in keys],5126,"SCALAR",None,True)
            q_acc=buf.acc([quat_x(k[1]) for k in keys],5126,"VEC4")
            samplers.append({"input":t_acc,"output":q_acc,"interpolation":"LINEAR"})
            chans.append({"sampler":len(samplers)-1,"target":{"node":IDX[bone],"path":"rotation"}})
        anims.append({"name":cname,"samplers":samplers,"channels":chans})
    gltf={"asset":{"version":"2.0","generator":"facet fixtures/human-motion/generate.py (procedural, in-repo)"},
      "scene":0,"scenes":[{"nodes":[IDX["hips"],mesh_node]}],
      "nodes":nodes,
      "meshes":[{"name":"body","primitives":[{"attributes":{"POSITION":p_acc,"JOINTS_0":j_acc,"WEIGHTS_0":w_acc},"indices":i_acc,"material":0}]}],
      "materials":[{"name":"kit","pbrMetallicRoughness":{"baseColorFactor":color,"metallicFactor":0,"roughnessFactor":0.8}}],
      "skins":[{"name":"human-rig","joints":[IDX[b[0]] for b in BONES],"skeleton":IDX["hips"],"inverseBindMatrices":ibm_acc}],
      "animations":anims,
      "buffers":[{"byteLength":len(buf.data),"uri":"data:application/octet-stream;base64,"+base64.b64encode(bytes(buf.data)).decode()}],
      "bufferViews":buf.views,"accessors":buf.accs}
    path=os.path.join(OUT,fname)
    open(path,"w",encoding="utf-8",newline="\n").write(json.dumps(gltf,indent=1)+"\n")
    return path
def make_ball():
    buf=Buf(); pos=[]; indices=[]; R=0.11; rings,segs=10,16
    for i in range(rings+1):
        phi=math.pi*i/rings
        for j in range(segs):
            th=2*math.pi*j/segs
            pos.append((R*math.sin(phi)*math.cos(th),R*math.cos(phi)+R,R*math.sin(phi)*math.sin(th)))
    for i in range(rings):
        for j in range(segs):
            a=i*segs+j; b=i*segs+(j+1)%segs; c=(i+1)*segs+j; d=(i+1)*segs+(j+1)%segs
            indices.extend([a,c,b,b,c,d])
    p=buf.acc(pos,5126,"VEC3",34962,True); ix=buf.acc(indices,5123,"SCALAR",34963)
    gltf={"asset":{"version":"2.0","generator":"facet fixtures/human-motion/generate.py (procedural, in-repo)"},
      "scene":0,"scenes":[{"nodes":[0]}],"nodes":[{"name":"ball","mesh":0}],
      "meshes":[{"name":"ball","primitives":[{"attributes":{"POSITION":p},"indices":ix,"material":0}]}],
      "materials":[{"name":"ball","pbrMetallicRoughness":{"baseColorFactor":[0.95,0.95,0.95,1],"metallicFactor":0,"roughnessFactor":0.6}}],
      "buffers":[{"byteLength":len(buf.data),"uri":"data:application/octet-stream;base64,"+base64.b64encode(bytes(buf.data)).decode()}],
      "bufferViews":buf.views,"accessors":buf.accs}
    path=os.path.join(OUT,"ball.gltf"); open(path,"w",encoding="utf-8",newline="\n").write(json.dumps(gltf,indent=1)+"\n"); return path
hero=make_actor("hero.gltf",[0.13,0.27,0.45,1],1.0)
partner=make_actor("partner.gltf",[0.55,0.16,0.16,1],0.97)
ball=make_ball()
def sha(p): return hashlib.sha256(open(p,'rb').read()).hexdigest()
FPS=30
clips=[]
for name,(dur,ch) in CLIPS.items():
    clips.append({"id":name,"duration_seconds":dur,"frames":[0,int(round(dur*FPS))],"fps":FPS,
      "joints_animated":sorted(ch.keys()),
      "hip_knee_ankle_degrees":{j:{"min":min(k[1] for k in ch[j]),"max":max(k[1] for k in ch[j])}
        for j in ("thigh_R","shin_R","foot_R","thigh_L","shin_L","foot_L") if j in ch}})
manifest={
 "fixture":"human-motion","version":1,
 "rights":{"basis":"Procedurally generated in-repo by generate.py; no external asset, scan, marketplace or stock material. Redistributable under the repository licence (AGPL-3.0, see /LICENSE). Missing-rights bundling block does not apply.",
   "provenance":"fixtures/human-motion/generate.py, deterministic, no seed/randomness, no network input"},
 "scale":{"units":"meters","axes":"right_handed_y_up","hero_height_m":round(HEIGHT,3),"partner_height_m":round(HEIGHT*0.97,3),
   "proportions":"adult, head-to-body ~1:7.5, thigh 0.43m, shin 0.43m, upper arm 0.28m, forearm 0.26m; ball radius 0.11m (size-5 football diameter 0.22m)"},
 "joints":[b[0] for b in BONES],
 "clips":clips,
 "assets":[{"id":"hero-rig","path":"hero.gltf","kind":"rig","sha256":sha(hero)},
           {"id":"partner-rig","path":"partner.gltf","kind":"rig","sha256":sha(partner)},
           {"id":"ball","path":"ball.gltf","kind":"mesh","sha256":sha(ball)}],
 "samples":{"still":"still.svg","motion":"motion.svg"}}
open(os.path.join(OUT,"manifest.json"),"w",encoding="utf-8",newline="\n").write(json.dumps(manifest,indent=2)+"\n")
scene={"version":"1.0","id":"human-motion-fixture","units":"meters","axes":"right_handed_y_up",
 "assets":[{"id":a["id"],"kind":a["kind"],"path":"fixtures/human-motion/"+a["path"],"sha256":a["sha256"]} for a in manifest["assets"]],
 "actors":[{"id":"hero","asset_id":"hero-rig"},{"id":"partner","asset_id":"partner-rig"},{"id":"ball-actor","asset_id":"ball"}],
 "clips":[{"id":"run-clip","actor_id":"hero","asset_id":"hero-rig","take":"run","start_frame":0,"end_frame":24},
          {"id":"plant-clip","actor_id":"hero","asset_id":"hero-rig","take":"plant","start_frame":24,"end_frame":39},
          {"id":"kick-clip","actor_id":"hero","asset_id":"hero-rig","take":"kick","start_frame":39,"end_frame":69},
          {"id":"partner-idle","actor_id":"partner","asset_id":"partner-rig","take":"plant","start_frame":0,"end_frame":15}],
 "contacts":[{"id":"plant-foot","actor_id":"hero","other_actor_id":"ball-actor","joint":"foot_L","start_frame":24,"end_frame":69},
             {"id":"kick-contact","actor_id":"hero","other_actor_id":"ball-actor","joint":"foot_R","start_frame":49,"end_frame":55}],
 "cameras":[{"id":"cam-a","focal_length_mm":35,"look_at_actor_id":"hero"}],
 "shots":[{"id":"shot-1","camera_id":"cam-a","clip_ids":["run-clip","plant-clip","kick-clip"],"start_frame":0,"end_frame":69}],
 "delivery":{"fps":30,"width":1920,"height":1080,"start_frame":0,"end_frame":69}}
open(os.path.join(OUT,"scene3d.json"),"w",encoding="utf-8",newline="\n").write(json.dumps(scene,indent=2)+"\n")
# SVG still + motion: 2D side FK from key angles (deg, + = forward swing)
def pose(thighR,shinR,footR,thighL,shinL,lean):
    # returns dict of 2D points (x forward, y up) meters
    hip=(0,0.90); sh=(hip[0]+0.55*math.sin(math.radians(lean)),hip[1]+0.55*math.cos(math.radians(lean)))
    head=(sh[0]+0.18*math.sin(math.radians(lean)),sh[1]+0.18*math.cos(math.radians(lean)))
    def leg(thigh,shin):
        knee=(hip[0]+0.44*math.sin(math.radians(thigh)),hip[1]-0.44*math.cos(math.radians(thigh)))
        ang=thigh-shin
        foot=(knee[0]+0.44*math.sin(math.radians(ang)),knee[1]-0.44*math.cos(math.radians(ang)))
        return knee,foot
    kR,fR=leg(thighR,shinR); kL,fL=leg(thighL,shinL)
    return {"hip":hip,"shoulder":sh,"head":head,"kneeR":kR,"footR":fR,"kneeL":kL,"footL":fL}
def svg_pose(p,color):
    def X(pt): return (200+pt[0]*220, 420-pt[1]*220)
    lines=[("hip","shoulder"),("shoulder","head"),("hip","kneeR"),("kneeR","footR"),("hip","kneeL"),("kneeL","footL")]
    s=""
    for a,b in lines:
        x1,y1=X(p[a]); x2,y2=X(p[b])
        s+=f'<line x1="{x1:.0f}" y1="{y1:.0f}" x2="{x2:.0f}" y2="{y2:.0f}" stroke="{color}" stroke-width="14" stroke-linecap="round"/>'
    hx,hy=X(p["head"]); s+=f'<circle cx="{hx:.0f}" cy="{hy-18:.0f}" r="24" fill="{color}"/>'
    return s
kick=pose(75,5,-15,8,14,16)
still=f'<svg xmlns="http://www.w3.org/2000/svg" width="640" height="480" viewBox="0 0 640 480"><rect width="640" height="480" fill="#eef3f8"/><line x1="0" y1="420" x2="640" y2="420" stroke="#8aa"/><circle cx="430" cy="396" r="24" fill="#fff" stroke="#333"/>{svg_pose(kick,"#224466")}<text x="16" y="28" font-family="sans-serif" font-size="15">Facet fixture still — kick contact, adult proportions 1.94m incl. head clearance scale</text></svg>\n'
# fix caption height
still=still.replace("1.94m incl. head clearance scale",f"{HEIGHT:.2f}m hero")
open(os.path.join(OUT,"still.svg"),"w",encoding="utf-8",newline="\n").write(still)
poses=[pose(-35,20,-10,40,90,5),pose(40,90,15,-35,20,8),pose(12,18,0,-38,95,10),pose(75,5,-15,8,14,16),pose(20,35,0,10,16,8)]
groups=""
for i,p in enumerate(poses):
    vals=";".join("1" if j==i else "0" for j in range(len(poses)))+";"+("1" if i==0 else "0")
    groups+=f'<g opacity="{1 if i==0 else 0}">{svg_pose(p,"#224466")}<animate attributeName="opacity" values="{vals}" dur="2.3s" repeatCount="indefinite"/></g>'
motion=f'<svg xmlns="http://www.w3.org/2000/svg" width="640" height="480" viewBox="0 0 640 480"><rect width="640" height="480" fill="#eef3f8"/><line x1="0" y1="420" x2="640" y2="420" stroke="#8aa"/><circle cx="430" cy="396" r="24" fill="#fff" stroke="#333"/>{groups}<text x="16" y="28" font-family="sans-serif" font-size="15">run → plant → kick motion sample (69 frames @30fps)</text></svg>\n'
open(os.path.join(OUT,"motion.svg"),"w",encoding="utf-8",newline="\n").write(motion)
print("height",HEIGHT,"assets",[(a["path"],a["sha256"][:12]) for a in manifest["assets"]])
