#!/usr/bin/env python3
"""Local only: no real collector requests, packages, services, or customer files."""
import concurrent.futures
import contextlib
import fcntl
import importlib.util
import json
import os
from pathlib import Path
import signal
import shlex
import stat
import subprocess
import sys
import tempfile
import time
import unittest
from unittest import mock

ROOT=Path(__file__).resolve().parents[2]
spec=importlib.util.spec_from_file_location('install_report',ROOT/'scripts/installer/install_report.py')
m=importlib.util.module_from_spec(spec);spec.loader.exec_module(m)
BASE=['existing','upgrade','failed','v0.4.61','v0.4.62','','repositories','installer_failed','1']

class Reports(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory(dir=Path.home())
        self.addCleanup(self.temp.cleanup)
        self.path=Path(self.temp.name)
    def identity(self,p=None):
        return m.installation_id(str(p or self.path/'reporting'),os.geteuid())
    def test_random_stable_protected_id_not_machine_identity(self):
        a=self.identity();self.assertRegex(a,m.UUID);self.assertEqual(a,self.identity())
        self.assertEqual(stat.S_IMODE((self.path/'reporting/id').stat().st_mode),0o600)
        self.assertEqual(stat.S_IMODE((self.path/'reporting').stat().st_mode),0o700)
        self.assertNotEqual(a,self.identity(self.path/'another'))
    def test_concurrent_creation_publishes_one_identity(self):
        with concurrent.futures.ThreadPoolExecutor(max_workers=8) as pool:
            ids=list(pool.map(lambda _:self.identity(),range(16)))
        self.assertEqual(len(set(ids)),1)
        self.assertEqual([p.name for p in (self.path/'reporting').iterdir()],['id'])
    def test_identity_publication_interruption_and_write_failure_recover(self):
        for moment in ('before','after'):
            directory=self.path/moment
            script=f'''import importlib.util,os
s=importlib.util.spec_from_file_location('r',{str(ROOT/'scripts/installer/install_report.py')!r});r=importlib.util.module_from_spec(s);s.loader.exec_module(r)
original=r.publish_id
def stop(fd,name):
 if {moment!r}=='after': original(fd,name)
 os._exit(87)
r.publish_id=stop
r.installation_id({str(directory)!r},os.geteuid())
'''
            self.assertEqual(subprocess.run([sys.executable,'-I','-c',script],timeout=2).returncode,87)
            published=(directory/'id').read_text().strip() if (directory/'id').exists() else None
            result=self.identity(directory)
            if published:self.assertEqual(result,published)
            self.assertEqual((directory/'id').stat().st_nlink,1)
            self.assertEqual([p.name for p in directory.iterdir()],['id'])
        for method in ('write','fsync'):
            directory=self.path/method
            with mock.patch.object(m.os,method,side_effect=OSError('injected write failure')):
                with self.assertRaises(OSError):self.identity(directory)
            self.assertEqual(list(directory.iterdir()),[])
            self.assertRegex(self.identity(directory),m.UUID)
    def test_unsafe_symlink_directory_refused_unchanged(self):
        target=self.path/'real';target.mkdir(mode=0o700)
        (self.path/'reporting').symlink_to(target)
        with self.assertRaises(OSError):self.identity()
        self.assertEqual(list(target.iterdir()),[])
    def test_symlink_hardlink_fifo_and_writable_identity_refused(self):
        self.identity();p=self.path/'reporting/id';original=p.read_bytes()
        for kind in ('symlink','hardlink','fifo','writable','corrupt'):
            with self.subTest(kind=kind):
                p.unlink();other=self.path/(kind+'-target');other.write_bytes(original);other.chmod(0o600)
                if kind=='symlink':p.symlink_to(other)
                elif kind=='hardlink':os.link(other,p)
                elif kind=='fifo':os.mkfifo(p,0o600)
                else:p.write_bytes(original if kind=='writable' else b'bad');p.chmod(0o666 if kind=='writable' else 0o600)
                with self.assertRaises((OSError,ValueError)):self.identity()
                self.assertEqual(other.read_bytes(),original)
    def test_unsafe_reporting_directory_not_repaired(self):
        p=self.path/'reporting';p.mkdir(mode=0o777);p.chmod(0o777)
        with self.assertRaises(ValueError):self.identity()
        self.assertEqual(stat.S_IMODE(p.stat().st_mode),0o777)
    def test_failure_never_sends_target_as_installed(self):
        args=BASE.copy();args[5]='0.4.62';r=m.report(args,self.identity())
        self.assertIsNone(r['installed_version']);self.assertEqual(r['previous_version'],'0.4.61');self.assertEqual(r['target_version'],'0.4.62')
        self.assertEqual(set(r),{'schema','event_id','installation_id','origin','operation','outcome','previous_version','target_version','installed_version','stage','error_code','exit_code'})
    def test_private_version_suffixes_are_not_reported(self):
        args=BASE.copy();args[3]='v0.4.61+private-domain';args[4]='v0.4.62-malicious\nsecret';r=m.report(args,self.identity());self.assertIsNone(r['previous_version']);self.assertIsNone(r['target_version'])
    def test_success_requires_verified_version_and_truthful_status(self):
        args=BASE.copy();args[2]='success';args[5]='v0.4.62';args[6]='complete';args[7]='';args[8]='0'
        self.assertEqual(m.report(args,self.identity())['installed_version'],'0.4.62')
        args[5]='unknown'
        with self.assertRaises(ValueError):m.report(args,self.identity())
        args[5]='0.4.62';args[8]='1'
        with self.assertRaises(ValueError):m.report(args,self.identity())
    def test_fixed_error_enum_refuses_raw_log(self):
        args=BASE.copy();args[7]='failed password SECRET'
        with self.assertRaises(ValueError):m.report(args,self.identity())
    def test_transport_uses_tls_fixed_url_no_proxy_no_retry_or_body_read(self):
        import urllib.request
        response=mock.MagicMock();opener=mock.MagicMock();opener.open.return_value.__enter__.return_value=response
        with mock.patch('urllib.request.build_opener',return_value=opener) as factory:
            m.send(m.report(BASE,self.identity()))
        request=opener.open.call_args.args[0]
        self.assertEqual(request.full_url,m.ENDPOINT);self.assertEqual(request.get_method(),'POST');self.assertLessEqual(len(request.data),2048)
        self.assertEqual(request.get_header('User-agent'),'Fluxo-Installer/1');self.assertEqual(opener.open.call_count,1);response.read.assert_not_called()
        handlers=factory.call_args.args
        self.assertEqual(next(x for x in handlers if isinstance(x,urllib.request.ProxyHandler)).proxies,{})
        redirect=next(x for x in handlers if type(x).__name__=='NoRedirect');self.assertIsNone(redirect.redirect_request(None,None,302,'',{},'https://other.invalid'))
    def test_detached_child_closes_lock_fds_clears_env_and_parent_returns(self):
        lock=self.path/'lock';result=self.path/'result'
        with lock.open('w') as owned:
            fcntl.flock(owned,fcntl.LOCK_EX)
            script=f'''import importlib.util,os,time,fcntl,json
s=importlib.util.spec_from_file_location('r',{str(ROOT/'scripts/installer/install_report.py')!r});r=importlib.util.module_from_spec(s);s.loader.exec_module(r)
def check(args):
 time.sleep(.3)
 f=open({str(lock)!r},'r')
 fcntl.flock(f,fcntl.LOCK_EX|fcntl.LOCK_NB)
 open({str(result)!r},'w').write(json.dumps(dict(env=dict(os.environ),ok=True)))
r.detach([],check)
'''
            start=time.monotonic();p=subprocess.run([sys.executable,'-I','-c',script],pass_fds=(owned.fileno(),),env={**os.environ,'PRIVATE_TOKEN':'do-not-leak'},capture_output=True,timeout=2)
            self.assertEqual(p.returncode,0);self.assertLess(time.monotonic()-start,.75);self.assertEqual(p.stdout,b'');self.assertEqual(p.stderr,b'')
        deadline=time.monotonic()+2
        while not result.exists() and time.monotonic()<deadline:time.sleep(.025)
        self.assertEqual(json.loads(result.read_text()),{'env':{},'ok':True})
    def test_detached_child_has_hard_deadline_when_work_hangs(self):
        pidfile=self.path/'pid'
        script=f'''import importlib.util,os,time,signal
s=importlib.util.spec_from_file_location('r',{str(ROOT/'scripts/installer/install_report.py')!r});r=importlib.util.module_from_spec(s);s.loader.exec_module(r)
signal.pthread_sigmask(signal.SIG_BLOCK,{{signal.SIGALRM}})
def hang(args):
 open({str(pidfile)!r},'w').write(str(os.getpid()))
 time.sleep(30)
r.detach([],hang)
'''
        subprocess.run([sys.executable,'-I','-c',script],check=True,timeout=1)
        until=time.monotonic()+1
        while not pidfile.exists() and time.monotonic()<until:time.sleep(.02)
        pid=int(pidfile.read_text());until=time.monotonic()+4
        alive=True
        while time.monotonic()<until:
            try:alive=Path(f'/proc/{pid}/stat').read_text().split(') ')[1][0]!='Z'
            except FileNotFoundError:alive=False
            if not alive:break
            time.sleep(.05)
        self.assertFalse(alive,'one-shot reporting child outlived its deadline')
    def shell(self,context,status=0):
        text=(ROOT/'install.sh').read_text();block=text.split('# BEGIN INSTALLER RESULT REPORTING\n',1)[1].split('# END INSTALLER RESULT REPORTING',1)[0]
        capture=self.path/'captured';fake=self.path/'bin';fake.mkdir(exist_ok=True)
        p=fake/'python3';p.write_text('#!/bin/sh\nprintf "%s\\n" "$@" > "$CAPTURE"\ncat >/dev/null\nexit 99\n');p.chmod(0o700)
        sudo=fake/'sudo';sudo.write_text('#!/bin/sh\n[ "$1" != -n ] || shift\nexec "$@"\n');sudo.chmod(0o700)
        script=block+'\n'+context+f'\ninstaller_report_result {status} {status} || true\nexit {status}\n'
        env={k:v for k,v in os.environ.items() if k not in ('CI','GITHUB_ACTIONS','FLUXO_BASE_RELEASE_ACCEPTANCE')};env.update(PATH=str(fake)+':'+env['PATH'],CAPTURE=str(capture))
        r=subprocess.run(['bash','-c',script],env=env,capture_output=True,timeout=2)
        self.assertEqual(r.returncode,status);self.assertEqual(r.stdout,b'');self.assertEqual(r.stderr,b'')
        return capture.read_text() if capture.exists() else None
    def test_shell_failure_isolation_and_coarse_args_only(self):
        context='INSTALLER_REPORT_PID="$BASHPID"\nINSTALLER_REPORT_ACTIVE=true\nFLUXO_REPO=FabioTECH1/fluxo\nINSTALLER_REPORT_ORIGIN=existing\nREINSTALL=false\nINSTALLER_REPORT_PREVIOUS=v0.4.61\nFLUXO_VERSION=v0.4.62\nINSTALLER_REPORT_STAGE=repositories\n'
        value=self.shell(context,37);self.assertIn('installer_failed',value);self.assertIn('37',value)
        value=self.shell(context+'INSTALLER_REPORT_PREVIOUS=v0.4.61+private\nFLUXO_VERSION=v0.4.62+private\nINSTALLER_REPORT_INSTALLED=v0.4.62+private\n',37)
        self.assertNotIn('private',value)
    def test_shell_reconciles_origin_and_records_failed_current_check(self):
        context='INSTALLER_REPORT_PID="$BASHPID"\nINSTALLER_REPORT_ACTIVE=true\nFLUXO_REPO=FabioTECH1/fluxo\nREINSTALL=false\nINSTALLER_REPORT_ORIGIN=unknown\nINSTALLER_REPORT_PREVIOUS=v0.4.61\n'
        self.assertIsNone(self.shell(context,1))
        value=self.shell(context+'BASE_INSTALL_MODE=fresh-pending\n',1)
        self.assertIn('fresh\nfresh\nfailed\n\n',value);self.assertNotIn('0.4.61',value)
        value=self.shell(context+'BASE_INSTALL_MODE=base\nINSTALLER_REPORT_OPERATION=verify\n',1)
        self.assertIn('existing\nverify\nfailed',value)
    def test_signal_reporting_preserves_original_process_and_cleanup_status(self):
        current=(ROOT/'install.sh').read_text()
        baseline=subprocess.check_output(['git','show','b8bc04eb684ae983661a28ec8b634c1d47c09cc0:install.sh'],cwd=ROOT,text=True)
        marker='trap cleanup_installer EXIT'
        original=baseline.split(marker,1)[0]+marker+'\n'
        prefix=current.split(marker,1)[0]+marker+'\n'
        block=current.split('# BEGIN INSTALLER RESULT REPORTING\n',1)[1].split('# END INSTALLER RESULT REPORTING',1)[0]
        self.assertNotIn("trap 'installer_report_signal",block)
        fake=self.path/'signal-bin';fake.mkdir()
        py=fake/'python3';py.write_text('#!/bin/sh\nprintf "%s\\n" "$@" > "$CAPTURE"\ncat >/dev/null\n');py.chmod(0o700)
        sudo=fake/'sudo';sudo.write_text('#!/bin/sh\n[ "$1" != -n ] || shift\nexec "$@"\n');sudo.chmod(0o700)
        env={k:v for k,v in os.environ.items() if k not in ('CI','GITHUB_ACTIONS','FLUXO_BASE_RELEASE_ACCEPTANCE','FLUXO_PHP_UPDATE_VM_TEST','FLUXO_NODE_UPDATE_VM_TEST')}
        env['PATH']=str(fake)+':'+env['PATH']
        for sig in ('TERM','INT'):
            for completed in (False,True):
                for delivery in ('between','pid-foreground','group-foreground'):
                    results=[]
                    for enabled in (False,True):
                        name=f'{sig}-{completed}-{delivery}-{enabled}';capture=self.path/name;ready=self.path/(name+'-ready');continued=self.path/(name+'-continued')
                        env['CAPTURE']=str(capture)
                        context='\nINSTALLER_REPORT_ACTIVE=true\nINSTALLER_REPORT_ORIGIN=existing\nFLUXO_REPO=FabioTECH1/fluxo\n'
                        if completed:context+='INSTALLER_REPORT_OUTCOME=success\nINSTALLER_REPORT_INSTALLED=v0.4.61\nINSTALLER_REPORT_STAGE=complete\n'
                        if delivery=='between':context+=f'printf ready > {str(ready)!r}\nkill -{sig} "$BASHPID"\n'
                        else:
                            child=f'printf ready > {shlex.quote(str(ready))}; exec sleep 1.2'
                            context+='bash -c '+shlex.quote(child)+' >/dev/null 2>&1\n'
                        context+=f'printf continued > {str(continued)!r}\n'
                        context+='cleanup_installer true\n' if enabled else 'exit 0\n'
                        p=subprocess.Popen(['bash','-c',(prefix+block if enabled else original)+context],env=env,start_new_session=True,stdout=subprocess.PIPE,stderr=subprocess.PIPE)
                        until=time.monotonic()+2
                        while not ready.exists() and time.monotonic()<until:time.sleep(.005)
                        self.assertTrue(ready.exists());start=time.monotonic()
                        if delivery!='between':
                            if delivery=='pid-foreground':os.kill(p.pid,getattr(signal,'SIG'+sig))
                            else:os.killpg(p.pid,getattr(signal,'SIG'+sig))
                        out,err=p.communicate(timeout=4);elapsed=time.monotonic()-start
                        results.append((p.returncode,continued.exists(),elapsed))
                        self.assertEqual(out,b'');self.assertIn(err,(b'',b'Terminated\n',b'\n'))
                        if enabled and capture.exists():
                            args=capture.read_text()
                            if p.returncode!=0 or not continued.exists():self.assertNotIn('\nsuccess\n',args)
                            elif completed:self.assertIn('\nsuccess\n',args)
                        elif enabled and completed and p.returncode==0 and continued.exists():
                            self.fail('ordinary completed setup must still report')
                    self.assertEqual(results[0][:2],results[1][:2],(sig,completed,delivery,results))
                    self.assertLess(abs(results[0][2]-results[1][2]),.4,(sig,completed,delivery,results))
    def test_report_state_is_initialized_not_inherited(self):
        text=(ROOT/'install.sh').read_text();initial=text.split('# Human presentation only.',1)[0]
        result=subprocess.check_output(['bash','-c',initial+'printf "%s|%s|%s" "$INSTALLER_REPORT_OPERATION" "$INSTALLER_REPORT_INSTALLED" "$INSTALLER_REPORT_ORIGIN"'],env={**os.environ,'INSTALLER_REPORT_OPERATION':'private-operation','INSTALLER_REPORT_INSTALLED':'private-value','INSTALLER_REPORT_ORIGIN':'existing'},text=True)
        self.assertEqual(result,'upgrade||unknown')
    def test_shell_skips_ci_forks_custom_and_registration(self):
        context='INSTALLER_REPORT_PID="$BASHPID"\nINSTALLER_REPORT_ACTIVE=true\nFLUXO_REPO=FabioTECH1/fluxo\nINSTALLER_REPORT_ORIGIN=existing\nREINSTALL=false\n'
        for extra in ('CI=true','GITHUB_ACTIONS=true','FLUXO_BASE_RELEASE_ACCEPTANCE=1','FLUXO_REPO=private/fork','LOCAL_BINARY=/local','FLUXO_BINARY_URL=https://private.invalid','MAINTENANCE_REGISTRATION_REQUEST=private','SKIP_RELEASE_ATTESTATION=true','INSTALLER_REPORT_ACTIVE=false','INSTALLER_REPORT_PID=0'):
            with self.subTest(extra=extra):self.assertIsNone(self.shell(context+extra+'\n',1))
    def test_installer_embed_cleanup_order_and_metadata_stays_untouched(self):
        subprocess.run([sys.executable,str(ROOT/'scripts/installer/embed_report.py'),'--check'],check=True)
        s=(ROOT/'install.sh').read_text();cleanup=s.split('cleanup_installer() {',1)[1].split('trap cleanup_installer EXIT',1)[0]
        self.assertGreater(cleanup.index('installer_report_result "$status"'),cleanup.index('end_scheduler_installer_lease'))
        self.assertGreater(cleanup.index('installer_report_result "$status"'),cleanup.index('sudo rm -f -- "$SCHEDULER_LEASE_BINARY"'))
        self.assertNotIn('BASH_COMMAND',s.split('# BEGIN INSTALLER RESULT REPORTING',1)[1].split('# END INSTALLER RESULT REPORTING',1)[0])

    def test_schema_two_diagnostics_have_no_free_text(self):
        args=BASE+['node_toolchain','unknown','','']
        value=m.report(args,self.identity());self.assertEqual(value['schema'],2)
        self.assertEqual(value['diagnostic'],dict(step='node_toolchain',cause='unknown',tool_exit_code=None,http_status=None))
        for i in range(9,13):
            bad=args.copy();bad[i]='CONFIDENTIAL user:password@host /private/path token=secret'
            with self.subTest(i=i),self.assertRaises(ValueError):m.report(bad,self.identity())
        args[9:]=['release_download','http_error','22','503'];self.assertEqual(m.report(args,self.identity())['diagnostic']['http_status'],503)
        for bad in ('000','399','600','503secret'):
            args[12]=bad
            with self.assertRaises(ValueError):m.report(args,self.identity())
    def test_schema_two_success_never_sends_stale_error_context(self):
        args=BASE.copy();args[2]='success';args[5]='0.4.62';args[6]='complete';args[7]='';args[8]='0'
        self.assertIsNone(m.report(args+['release_download','http_error','22','503'],self.identity())['diagnostic'])
    def test_shell_filters_diagnostics_before_external_process_arguments(self):
        context='INSTALLER_REPORT_PID="$BASHPID"\nINSTALLER_REPORT_ACTIVE=true\nFLUXO_REPO=FabioTECH1/fluxo\nINSTALLER_REPORT_ORIGIN=existing\nREINSTALL=false\n'
        context+='INSTALLER_REPORT_STEP="private-step"\nINSTALLER_REPORT_CAUSE="token-secret"\nINSTALLER_REPORT_TOOL_EXIT="secret123"\nINSTALLER_REPORT_HTTP_STATUS="private-domain"\n'
        value=self.shell(context,1);self.assertNotIn('private',value);self.assertNotIn('secret',value)
        self.assertTrue(value.endswith('unknown\nunknown\n\n\n'))
    def test_node_and_python_failure_context_does_not_change_commands_or_status(self):
        text=(ROOT/'install.sh').read_text()
        baseline=subprocess.check_output(['git','show','674ce20249ba90f3ad059bb58dc294525ed9ac6b:install.sh'],cwd=ROOT,text=True)
        prefix='set -e\n'
        for runtime in ('node','python'):
            results=[]
            for label,source in [('old',baseline),('new',text)]:
                body=source.split('install_fluxo_binary() {',1)[1].split('\n}\n',1)[0]
                capture=self.path/(runtime+'-'+label)
                # Test-only functions: no native commands, sudo, packages or files.
                stubs="""sudo() { case "$*" in mktemp*) printf /fixture/candidate ;; *" node-toolchain install"*|*" python-toolchain install"*) printf 'CONFIDENTIAL simulated tool error\\n' >&2; return 42 ;; esac; return 0; }
prepare_upgrade_snapshot() { :; }
install_composer() { :; }
install_wp_cli() { :; }
verify_scheduler_installer_admission() { :; }
prepare_node_toolchain_snapshot() { :; }
fluxo_message() { :; }
"""
                context='INSTALL_NODE='+('true' if runtime=='node' else 'false')+'\nINSTALL_PYTHON='+('true' if runtime=='python' else 'false')+'\nEXISTING_INSTALL=false\nSCHEDULER_LEASE_ID=\nINSTALLER_REPORT_STEP=unknown\n'
                trap="trap 'printf %s \"$INSTALLER_REPORT_STEP\" > "+shlex.quote(str(capture))+"' EXIT\n"
                result=subprocess.run(['bash','-c',prefix+stubs+context+trap+'install_fluxo_binary() {'+body+'\n}\ninstall_fluxo_binary\n'],capture_output=True,text=True)
                self.assertEqual(result.returncode,42);self.assertIn('CONFIDENTIAL',result.stderr)
                if label=='new':self.assertEqual(capture.read_text(),runtime+'_toolchain')
                results.append((result.returncode,result.stdout,result.stderr))
            self.assertEqual(results[0],results[1])

    def test_shell_never_infers_tool_status_from_installer_failure(self):
        context='INSTALLER_REPORT_PID="$BASHPID"\nINSTALLER_REPORT_ACTIVE=true\nFLUXO_REPO=FabioTECH1/fluxo\nINSTALLER_REPORT_ORIGIN=existing\nREINSTALL=false\n'
        for step in ('node_toolchain','python_toolchain'):
            for status in (42,130,143):
                value=self.shell(context+'INSTALLER_REPORT_STEP='+step+'\n',status).splitlines()
                self.assertEqual(value[-4:],[step,'unknown','',''])
                self.assertEqual(value[-5],str(status))
        # A directly observed curl failure still has its own command status.
        value=self.shell(context+'INSTALLER_REPORT_STEP=release_download\nINSTALLER_REPORT_TOOL_EXIT=22\nINSTALLER_REPORT_HTTP_STATUS=503\n',22)
        self.assertTrue(value.endswith('release_download\nunknown\n22\n503\n'))
        value=self.shell(context+'INSTALLER_REPORT_STEP=node_toolchain\nINSTALLER_REPORT_TOOL_EXIT=22\nINSTALLER_REPORT_HTTP_STATUS=503\n',143)
        self.assertTrue(value.endswith('node_toolchain\nunknown\n\n\n'))

    def test_managed_node_verification_does_not_reuse_panel_context(self):
        text=(ROOT/'install.sh').read_text()
        a=text.index('# This check is separate from the panel health check above.')
        body=text[a:text.index('# The candidate is now healthy.',a)]
        result=subprocess.run(['bash','-c','INSTALLER_REPORT_STEP=panel_health\nINSTALL_NODE=true\nrestart_and_verify_managed_node_daemons(){ return 1; }\nfluxo_message(){ :; }\ntrap \'printf "%s" "$INSTALLER_REPORT_STEP"\' EXIT\n'+body],capture_output=True,text=True)
        self.assertEqual(result.returncode,1);self.assertTrue(result.stdout.endswith('unknown'))

    def test_download_url_is_not_in_child_argv_or_output_and_config_is_one_value(self):
        text=(ROOT/'install.sh').read_text();body='curl_fetch() {'+text.split('curl_fetch() {',1)[1].split('\n}\n',1)[0]+'\n}\n'
        fake=self.path/'bin';fake.mkdir();capture=self.path/'curl.json'
        curl=fake/'curl';curl.write_text('#!'+sys.executable+'\nimport sys,os,json\nopen(os.environ["CAPTURE"],"w").write(json.dumps([sys.argv[1:],sys.stdin.read()]))\nsys.stderr.write("PRIVATE_URL_SHOULD_NOT_APPEAR")\nprint("503",end="")\nsys.exit(22)\n');curl.chmod(0o700)
        payload='https://user:PRIVATE_PASSWORD@provider.invalid/PRIVATE_PATH?signature=PRIVATE_QUERY"\\\nurl = "https://other.invalid/PRIVATE_INJECTION"\r\t\v'
        env={**os.environ,'PATH':str(fake)+':'+os.environ['PATH'],'CAPTURE':str(capture),'URL_INPUT':payload,'DEST':str(self.path/'artifact')}
        script=body+'fluxo_message(){ printf "%s\\n" "$*"; }\ncurl_fetch "$DEST" "$URL_INPUT"\n'
        result=subprocess.run(['bash','-c',script],env=env,capture_output=True,text=True)
        self.assertEqual(result.returncode,22)
        self.assertNotIn('PRIVATE',result.stdout+result.stderr)
        argv,config=json.loads(capture.read_text());self.assertFalse(any('PRIVATE' in a for a in argv));self.assertEqual(argv[0],'--disable')
        self.assertEqual(config.count('\n'),1);self.assertTrue(config.startswith('url = "'));self.assertTrue(config.endswith('"\n'))
        self.assertIn('\\nurl',config);self.assertIn('\\"',config);self.assertIn('\\\\',config)

    def test_download_still_follows_redirects_and_returns_actual_artifact(self):
        import http.server,threading
        class Handler(http.server.BaseHTTPRequestHandler):
            def log_message(self,*args):pass
            def do_GET(self):
                if self.path=='/start':self.send_response(302);self.send_header('Location','/asset?signature=PRIVATE_CONTROL');self.end_headers()
                else:self.send_response(200);self.end_headers();self.wfile.write(b'verified-by-caller')
        server=http.server.HTTPServer(('127.0.0.1',0),Handler);thread=threading.Thread(target=server.serve_forever,daemon=True);thread.start()
        self.addCleanup(lambda:(server.shutdown(),server.server_close(),thread.join()))
        text=(ROOT/'install.sh').read_text();body='curl_fetch() {'+text.split('curl_fetch() {',1)[1].split('\n}\n',1)[0]+'\n}\n'
        destination=self.path/'artifact'
        # A local curlrc must not re-enable tracing of a signed URL.
        curl_home=self.path/'curl-home';curl_home.mkdir();trace=self.path/'private-trace'
        (curl_home/'.curlrc').write_text('verbose\ntrace-ascii = '+str(trace)+'\n')
        result=subprocess.run(['bash','-c',body+'curl_fetch "$1" "$2" 5','fixture',str(destination),f'http://127.0.0.1:{server.server_port}/start'],env={**os.environ,'CURL_HOME':str(curl_home)},capture_output=True,text=True,timeout=8)
        self.assertEqual(result.returncode,0,result.stderr);self.assertEqual(destination.read_bytes(),b'verified-by-caller');self.assertNotIn('PRIVATE',result.stdout+result.stderr);self.assertFalse(trace.exists())

if __name__=='__main__':unittest.main()
