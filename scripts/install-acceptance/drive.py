import os,pty,re,select,sys,time
# Answers prompts in order; a wrong answer first, then a right one.
ans=[('安装目录 \[','/etc/x'),('安装目录 \[','/srv/sp'),('面板端口','22'),('面板端口','443'),('管理员账号','root'),('管理员账号','admin'),
     ('管理员密码','short'),('管理员密码',''),('轻量安装？','y'),('内核参数？','y'),('开始？','y')]
pid,fd=pty.fork()
if pid==0: os.execvp('bash',['bash','install.sh'])
buf='';i=0;end=time.time()+3000
while time.time()<end:
    r,_,_=select.select([fd],[],[],5)
    if r:
        try: d=os.read(fd,4096)
        except OSError: break
        if not d: break
        s=d.decode('utf-8','replace'); buf+=s; sys.stdout.write(s); sys.stdout.flush()
        if i<len(ans) and re.search(ans[i][0]+r'[^\n]*(\]: |：)$',buf.split('\n')[-1]):
            os.write(fd,(ans[i][1]+'\n').encode()); i+=1; buf=''
print('\nexit',os.waitstatus_to_exitcode(os.waitpid(pid,0)[1]) if sys.version_info>=(3,9) else os.waitpid(pid,0)[1],'answers',i)
