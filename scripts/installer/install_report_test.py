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
import socket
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
HELPERS=(ROOT/'install.sh').read_text().split('# BEGIN INSTALLER RESULT REPORTING\n',1)[1].split('installer_report_result() {',1)[0]
BASE=['existing','upgrade','failed','v0.4.61','v0.4.62','','repositories','installer_failed','1']

class Reports(unittest.TestCase):
    def setUp(self):
        self.temp=tempfile.TemporaryDirectory(dir=Path.home())
        self.addCleanup(self.temp.cleanup)
        self.path=Path(self.temp.name)
    def identity(self,p=None):
        return m.installation_id(str(p or self.path/'reporting'),os.geteuid())
    def test_failure_context_uses_only_fixed_categories(self):
        report=m.report(BASE+['pnpm','registry_failed','1',''],self.identity())
        import io
        files={'/etc/os-release':'ID=ubuntu\nVERSION_ID="24.04"\nNAME=PRIVATE_CANARY',
               '/proc/meminfo':'MemAvailable: 1048576 kB\nPRIVATE_CANARY'}
        with mock.patch('builtins.open',side_effect=lambda path,**kw:io.StringIO(files[path])), \
             mock.patch.object(m.os,'statvfs',return_value=mock.Mock(f_bavail=5<<18,f_frsize=4096)), \
             mock.patch.object(m.os,'uname',return_value=mock.Mock(machine='aarch64',nodename='PRIVATE_CANARY')):
            result=m.delivery(report,'installer')
        self.assertEqual(result['schema'],3)
        self.assertEqual(result['diagnostic']['context'],dict(channel='installer',os='ubuntu_24',arch='arm64',memory='1_2',disk='5_10'))
        self.assertNotIn('PRIVATE_CANARY',json.dumps(result))
        self.assertLess(len(json.dumps(result)),2048)
        self.assertNotIn('context',report['diagnostic'])
        with self.assertRaises(ValueError):m.delivery(report,'PRIVATE_CANARY')
        with mock.patch.object(m,'failure_context',side_effect=OSError):
            self.assertIs(report,m.delivery(report,'dashboard'))

    def test_success_and_unchanged_never_probe_environment(self):
        with mock.patch.object(m,'failure_context') as probe:
            for outcome in ('success','unchanged'):
                result=m.report(['existing','verify',outcome,'0.4.74','0.4.74','0.4.74','complete','','0','finalize','unknown','',''],self.identity())
                self.assertIs(m.delivery(result,'installer'),result)
                self.assertEqual(result['schema'],2)
                self.assertIsNone(result['diagnostic'])
            probe.assert_not_called()

    def test_damaged_panel_detail_keeps_safe_fallback(self):
        base=BASE+['unknown','unknown','','']
        for detail in ('execution|installer_failed|scheduler_verify|PRIVATE_CANARY|1|','PRIVATE_CANARY'):
            result=m.delivery(m.panel_result(base,detail,self.identity()),'dashboard')
            self.assertEqual(result['diagnostic']['cause'],'unknown')
            self.assertEqual(result['diagnostic']['context']['channel'],'dashboard')
            self.assertNotIn('PRIVATE_CANARY',json.dumps(result))

    def test_cli_handoff_uses_no_command_output_and_clears_result(self):
        for result,expected in [('pnpm|http_error|502','pnpm http_error 1 502'),
                                ('PRIVATE_CANARY|PRIVATE_CANARY|500PRIVATE_CANARY','unknown unknown 1')]:
            (self.path/'result').write_text(result+'\n')
            cmd=HELPERS+"""
set -eu
installer_report_open
INSTALLER_REPORT_DIR=$1
installer_report_context runtime node_toolchain
installer_report_helper_failure 1 command_failed
test ! -e "$1/result"
installer_report_freeze
echo "$INSTALLER_REPORT_STEP $INSTALLER_REPORT_CAUSE $INSTALLER_REPORT_TOOL_EXIT $INSTALLER_REPORT_HTTP_STATUS"
"""
            self.assertEqual(subprocess.check_output(['bash','-c',cmd,'test',str(self.path)],text=True).strip(),expected)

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
    def shell(self,context,status=0,original_status=None,script_path="bash"):
        text=(ROOT/'install.sh').read_text();block=text.split('# BEGIN INSTALLER RESULT REPORTING\n',1)[1].split('# END INSTALLER RESULT REPORTING',1)[0]
        capture=self.path/'captured';fake=self.path/'bin';fake.mkdir(exist_ok=True)
        p=fake/'python3';p.write_text('#!/bin/sh\nprintf "%s\\n" "$@" > "$CAPTURE"\ncat >/dev/null\nexit 99\n');p.chmod(0o700)
        sudo=fake/'sudo';sudo.write_text('#!/bin/sh\n[ "$1" != -n ] || shift\nexec "$@"\n');sudo.chmod(0o700)
        script=block+'\n'+context+f'\ninstaller_report_result {status} {status if original_status is None else original_status} || true\nexit {status}\n'
        env={k:v for k,v in os.environ.items() if k not in ('CI','GITHUB_ACTIONS','FLUXO_BASE_RELEASE_ACCEPTANCE')};env.update(PATH=str(fake)+':'+env['PATH'],CAPTURE=str(capture))
        r=subprocess.run(['bash','-c',script,script_path],env=env,capture_output=True,timeout=2)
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
    def test_current_version_is_unchanged_unless_required_setup_fails(self):
        context='INSTALLER_REPORT_PID="$BASHPID"\nINSTALLER_REPORT_ACTIVE=true\nFLUXO_REPO=FabioTECH1/fluxo\nREINSTALL=false\nBASE_INSTALL_MODE=base\nINSTALLER_REPORT_ORIGIN=existing\nINSTALLER_REPORT_OPERATION=verify\nINSTALLER_REPORT_PREVIOUS=v0.4.61\nFLUXO_VERSION=v0.4.61\n'
        value=self.shell(context+'INSTALLER_REPORT_OUTCOME=unchanged\nINSTALLER_REPORT_INSTALLED=v0.4.61\nINSTALLER_REPORT_STAGE=complete\n',0)
        unchanged=m.report(value.splitlines()[2:],self.identity())
        self.assertEqual((unchanged['operation'],unchanged['outcome'],unchanged['exit_code']),('verify','unchanged',0))
        self.assertIsNone(unchanged['diagnostic'])
        value=self.shell(context+'INSTALLER_REPORT_STAGE=execution\nINSTALLER_REPORT_STEP=scheduler_setup\nINSTALLER_REPORT_CAUSE=command_failed\nINSTALLER_REPORT_TOOL_EXIT=1\n',1)
        failed=m.report(value.splitlines()[2:],self.identity())
        self.assertEqual((failed['operation'],failed['outcome'],failed['stage'],failed['exit_code']),('verify','failed','execution',1))
        self.assertIsNone(failed['installed_version'])
        self.assertEqual(failed['diagnostic'],{'step':'scheduler_setup','cause':'command_failed','tool_exit_code':1,'http_status':None})
    def test_early_success_consumes_piped_script_without_executing_tail(self):
        marker = 'trap cleanup_installer EXIT'
        prefix = (ROOT/'install.sh').read_text().split(marker, 1)[0] + marker
        script = self.path/'piped.sh'
        script.write_text(prefix + '\ncleanup_installer true\necho Unexpected\n' + '# padding\n'*50000)
        result = subprocess.run(['bash','-o','pipefail','-c','cat "$1" | bash -s --','_',str(script)],
                                text=True,capture_output=True,timeout=8)
        self.assertEqual((result.returncode,result.stdout,result.stderr),(0,'',''))

    def test_signal_reporting_preserves_original_process_and_cleanup_status(self):
        current=(ROOT/'install.sh').read_text()
        baseline=subprocess.check_output(['git','show','5b242621bdc60370b2a449f900f854387fe3e19e:install.sh'],cwd=ROOT,text=True)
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
                        if enabled:
                            context+='installer_report_open\ninstaller_report_context '+('complete finalize' if completed else 'service service_start')+'\n'
                        if delivery=='between':context+=f'printf ready > {str(ready)!r}\nkill -{sig} "$BASHPID"\n'
                        else:
                            child=f'printf ready > {shlex.quote(str(ready))}; exec sleep 1.2'
                            context+=('installer_report_run ' if enabled else '')+'bash -c '+shlex.quote(child)+' >/dev/null 2>&1\n'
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

    def test_panel_handoff_suppresses_a_second_send_only_in_the_worker_stage(self):
        context="""INSTALLER_REPORT_PID="$BASHPID"
INSTALLER_REPORT_ACTIVE=true
FLUXO_REPO=FabioTECH1/fluxo
INSTALLER_REPORT_ORIGIN=existing
REINSTALL=false
INSTALLER_REPORT_INSTALLED=0.4.73
INSTALLER_REPORT_OUTCOME=success
"""
        staged='/var/lib/fluxo-panel-update/stage-1234/install.sh'
        self.assertIsNone(self.shell(context+'FLUXO_PANEL_REPORT=1',script_path=staged))
        self.assertIn('--wait',self.shell(context+'FLUXO_PANEL_REPORT=',script_path=staged))
        ssh=self.shell(context+'FLUXO_PANEL_REPORT=1')
        self.assertNotIn('--wait',ssh)
        self.assertIn('success',ssh)

    def test_panel_result_matches_ssh_and_drops_invalid_detail(self):
        args=BASE+['unknown','unknown','','']
        identity=self.identity()
        detail='release|installer_failed|release_download|http_error|22|503'
        expected=m.report(args[:6]+['release','installer_failed','1','release_download','http_error','22','503'],identity)
        actual=m.panel_result(args,detail,identity)
        self.assertNotEqual(actual.pop('event_id'),expected.pop('event_id'))
        self.assertEqual(actual,expected)
        for i in range(6):
            fields=detail.split('|')
            fields[i]='SECRET@example.invalid'
            result=m.panel_result(args,'|'.join(fields),identity)
            self.assertNotIn('SECRET',json.dumps(result))
            self.assertEqual(result['diagnostic']['step'],'unknown')
            self.assertIsNone(result['installed_version'])
        args[2]='success'
        args[5:9]=[args[4],'complete','','0']
        result=m.panel_result(args,detail,identity)
        self.assertIsNone(result['diagnostic'])
        self.assertIsNone(result['error_code'])
        self.assertEqual(result['installed_version'],'0.4.62')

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
        baseline=subprocess.check_output(['git','show','5b242621bdc60370b2a449f900f854387fe3e19e:install.sh'],cwd=ROOT,text=True)
        prefix=HELPERS+'set -e\n'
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
                context='INSTALL_NODE='+('true' if runtime=='node' else 'false')+'\nINSTALL_PYTHON='+('true' if runtime=='python' else 'false')+'\nINSTALL_GO=false\nEXISTING_INSTALL=false\nSCHEDULER_LEASE_ID=\nINSTALLER_REPORT_STEP=unknown\n'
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
        result=subprocess.run(['bash','-c',HELPERS+'INSTALLER_REPORT_STEP=panel_health\nINSTALL_NODE=true\nrestart_and_verify_managed_node_daemons(){ return 1; }\nfluxo_message(){ :; }\ntrap \'printf "%s" "$INSTALLER_REPORT_STEP"\' EXIT\n'+body],capture_output=True,text=True)
        self.assertEqual(result.returncode,1);self.assertTrue(result.stdout.endswith('managed_daemons'))

    def test_context_channel_is_private_unlinked_and_filters_before_storage(self):
        script=HELPERS+'''set -euo pipefail
installer_report_open
test -n "$INSTALLER_REPORT_FD"
test "$(stat -Lc '%a:%h' /proc/self/fd/$INSTALLER_REPORT_FD)" = 600:0
installer_report_context 'PRIVATE_DOMAIN' 'PRIVATE_ACCOUNT'
installer_report_failure 'PRIVATE_TOKEN' 'PRIVATE_PASSWORD' 'PRIVATE_IP'
cat /proc/self/fd/$INSTALLER_REPORT_FD
installer_report_freeze
test -z "$INSTALLER_REPORT_FD"
'''
        result=subprocess.run(['bash','-c',script],capture_output=True,text=True,timeout=2)
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertEqual(result.stdout,'preflight|unknown|unknown||\n')

    def test_context_write_under_file_size_limit_preserves_exit_and_cleanup(self):
        for record_context in (False,True):
            script=HELPERS+'''set -euo pipefail
ulimit -c 0
ulimit -f 0
trap 'printf "cleanup\\n"' EXIT
installer_report_open
'''+('installer_report_context service service_health\n' if record_context else '')+'''printf 'continued\\n'
exit 47
'''
            result=subprocess.run(['bash','-c',script],capture_output=True,text=True,timeout=2)
            self.assertEqual(result.returncode,47,result.stderr)
            self.assertEqual(result.stdout,'continued\ncleanup\n')
            self.assertEqual(result.stderr,'')

    def test_failed_context_unlink_disables_channel_before_any_write(self):
        temporary=self.path/'unlinked-failure'
        script=HELPERS+'''set -euo pipefail
mktemp() { : > "$CONTEXT_FIXTURE"; printf '%s\\n' "$CONTEXT_FIXTURE"; }
rm() { return 13; }
installer_report_open
test -z "${INSTALLER_REPORT_FD:-}"
installer_report_context service service_health
installer_report_failure command_failed 47
installer_report_freeze
'''
        result=subprocess.run(['bash','-c',script],env={**os.environ,'CONTEXT_FIXTURE':str(temporary)},capture_output=True,text=True,timeout=2)
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertEqual(result.stdout,'');self.assertEqual(result.stderr,'')
        self.assertEqual(temporary.read_bytes(),b'')

    def test_staged_upgrade_continuation_reports_upgrade_instead_of_verify(self):
        source=(ROOT/'install.sh').read_text()
        function='skip_current_fluxo_release() {'+source.split('skip_current_fluxo_release() {',1)[1].split('\n}\n',1)[0]+'\n}\n'
        script=HELPERS+'''set -euo pipefail
MIGRATE_PHP_REPOSITORY=false
REINSTALL=false
LOCAL_BINARY=""
FLUXO_REPO=FabioTECH1/fluxo
SKIP_RELEASE_ATTESTATION=false
REQUESTED_FLUXO_VERSION=latest
FLUXO_VERSION=v0.4.61
sudo() {
 case "$*" in
  -v|'test -e /var/lib/fluxo/execution-readers.json'|'systemctl is-active --quiet fluxo') return 0 ;;
  '/usr/local/bin/fluxo --version') printf 'fluxo version 0.4.61\\n' ;;
  '/usr/local/bin/fluxo --installer-execution-support') printf '1\\n' ;;
  'python3 - '*) cat >/dev/null ;;
  *) printf 'Unexpected fixture invocation\\n' >&2; return 99 ;;
 esac
}
validate_existing_fluxo_installation() { EXISTING_INSTALL=true; }
detect_existing_dashboard_runtime() { :; }
wait_for_fluxo_dashboard() { return 1; }
'''+function+'''skip_current_fluxo_release
printf 'operation=%s\\n' "$INSTALLER_REPORT_OPERATION"
'''
        result=subprocess.run(['bash','-c',script],capture_output=True,text=True,timeout=2)
        self.assertEqual(result.returncode,0,result.stderr)
        self.assertIn('staged Fluxo upgrade',result.stdout)
        self.assertTrue(result.stdout.endswith('operation=upgrade\n'))
        self.assertEqual(result.stderr,'')

    def test_nested_invocation_status_survives_without_output_or_cleanup_context(self):
        context='INSTALLER_REPORT_PID="$BASHPID"\nINSTALLER_REPORT_ACTIVE=true\nFLUXO_REPO=FabioTECH1/fluxo\nINSTALLER_REPORT_ORIGIN=existing\nREINSTALL=false\n'
        context+='''installer_report_open
installer_report_context packages composer_install
captured="$(installer_report_run /bin/sh -c 'echo PRIVATE_TOKEN; echo PRIVATE_HOST >&2; exit 42' 2>/dev/null)"
installer_report_freeze
# Later rollback must not replace the original result.
installer_report_context service service_start
installer_report_failure command_failed 17
'''
        value=self.shell(context,1)
        self.assertNotIn('PRIVATE',value)
        self.assertTrue(value.endswith('composer_install\ncommand_failed\n42\n\n'))
        self.assertIn('\npackages\ninstaller_failed\n1\n',value)

    def test_unavailable_context_channel_is_optional_and_does_not_change_status(self):
        script=HELPERS+'''set -euo pipefail
mktemp() { return 12; }
installer_report_open
installer_report_context runtime python_toolchain
installer_report_run /bin/sh -c 'exit 47'
echo MUST_NOT_CONTINUE
'''
        result=subprocess.run(['bash','-c',script],capture_output=True,text=True,timeout=2)
        self.assertEqual(result.returncode,47);self.assertEqual(result.stdout,'');self.assertEqual(result.stderr,'')

    def test_new_context_clears_prior_status_and_cleanup_failure_overrides_it(self):
        context='INSTALLER_REPORT_PID="$BASHPID"\nINSTALLER_REPORT_ACTIVE=true\nFLUXO_REPO=FabioTECH1/fluxo\nINSTALLER_REPORT_ORIGIN=existing\nREINSTALL=false\n'
        context+='''installer_report_open
installer_report_context release release_download
installer_report_failure http_error 22 503
installer_report_context service service_configuration
installer_report_freeze
'''
        value=self.shell(context,1)
        self.assertTrue(value.endswith('service_configuration\nunknown\n\n\n'))
        value=self.shell(context,1,original_status=0)
        self.assertIn('\ncleanup\ncleanup_failed\n1\ncleanup\ncleanup_failed\n\n\n',value)
        value=self.shell(context+'INSTALLER_REPORT_ERROR=preparation_required\n',1)
        self.assertTrue(value.endswith('compatibility\ncompatibility_required\n\n\n'))

    def test_actual_tool_subshells_preserve_download_failure_and_temp_cleanup(self):
        current=(ROOT/'install.sh').read_text()
        baseline=subprocess.check_output(['git','show','5b242621bdc60370b2a449f900f854387fe3e19e:install.sh'],cwd=ROOT,text=True)
        fake=self.path/'tool-bin';fake.mkdir()
        curl=fake/'curl';curl.write_text('#!/bin/sh\necho PRIVATE_DOWNLOAD_HOST >&2\nprintf 503\nexit 22\n');curl.chmod(0o700)
        for name in ('install_composer','install_wp_cli'):
            results=[]
            for label,source in [('old',baseline),('new',current)]:
                temporary=self.path/(name+'-'+label);temporary.mkdir()
                fn=name+'() ('+source.split(name+'() (',1)[1].split('\n)\n',1)[0]+'\n)\n'
                curlfn='curl_fetch() {'+source.split('curl_fetch() {',1)[1].split('\n}\n',1)[0]+'\n}\n'
                setup=HELPERS+'set -Eeuo pipefail\n'+curlfn+fn+'''fluxo_message() { printf '%s\\n' "$*"; }
COMPOSER_VERSION=2.10.2
WP_CLI_VERSION=2.12.0
installer_report_open
installer_report_context packages '''+('composer_install' if name=='install_composer' else 'wp_cli_install')+'\n'
                diagnostic=self.path/(name+'-diagnostic')
                if label=='new':
                    setup+="trap 'status=$?; installer_report_freeze; printf \"%s|%s|%s|%s\" \"$INSTALLER_REPORT_STEP\" \"$INSTALLER_REPORT_CAUSE\" \"$INSTALLER_REPORT_TOOL_EXIT\" \"$INSTALLER_REPORT_HTTP_STATUS\" > "+shlex.quote(str(diagnostic))+"; exit \"$status\"' EXIT\n"
                result=subprocess.run(['bash','-c',setup+name],env={**os.environ,'PATH':str(fake)+':'+os.environ['PATH'],'TMPDIR':str(temporary)},capture_output=True,text=True,timeout=2)
                results.append((result.returncode,result.stdout,result.stderr))
                self.assertEqual(result.returncode,22);self.assertEqual(list(temporary.iterdir()),[])
            self.assertEqual(results[0],results[1])
            self.assertEqual(diagnostic.read_text(),('composer_install' if name=='install_composer' else 'wp_cli_install')+'|http_error|22|503')
            self.assertNotIn('PRIVATE',diagnostic.read_text())

    def test_latest_release_resolution_keeps_direct_http_status_from_substitution(self):
        source=(ROOT/'install.sh').read_text()
        entry=source.split('# Resolve the release before making system changes',1)[1].split('\nskip_current_fluxo_release() {',1)[0]
        entry='# Resolve the release before making system changes'+entry
        for code,http,cause in [(22,503,'http_error'),(6,0,'dns_failed'),(28,0,'timeout')]:
            setup=HELPERS+'''set -euo pipefail
LOCAL_BINARY=""
FLUXO_VERSION=latest
installer_report_open
curl() { printf '%s\\n%s' '''+str(http)+''' 'https://github.com/FabioTECH1/fluxo/releases/latest'; return '''+str(code)+'''; }
fluxo_message() { :; }
trap 'installer_report_freeze; printf "DIAGNOSTIC=%s|%s|%s|%s\\n" "$INSTALLER_REPORT_STEP" "$INSTALLER_REPORT_CAUSE" "$INSTALLER_REPORT_TOOL_EXIT" "$INSTALLER_REPORT_HTTP_STATUS"' EXIT
'''
            result=subprocess.run(['bash','-c',setup+entry],capture_output=True,text=True,timeout=2)
            self.assertEqual(result.returncode,1)
            self.assertIn(f'DIAGNOSTIC=release_download|{cause}|{code}|'+('503' if http else '')+'\n',result.stdout)

    def test_binary_runtime_success_and_failure_match_parent_baseline(self):
        current=(ROOT/'install.sh').read_text()
        baseline=subprocess.check_output(['git','show','5b242621bdc60370b2a449f900f854387fe3e19e:install.sh'],cwd=ROOT,text=True)
        for failure in ('none','copy','node','python','publish'):
            results=[]
            for label,source in [('old',baseline),('new',current)]:
                body='install_fluxo_binary() {'+source.split('install_fluxo_binary() {',1)[1].split('\n}\n',1)[0]+'\n}\n'
                trace=self.path/(failure+'-'+label+'-calls')
                script=HELPERS+'''set -Eeuo pipefail
INSTALL_NODE=true
INSTALL_PYTHON=true
INSTALL_GO=false
NODE_EXPLICIT=true
EXISTING_INSTALL=false
SCHEDULER_LEASE_ID=""
PREPARED_BINARY=/fixture/prepared
INSTALLER_APT_ENV=()
COMPOSER_VERSION=2.10.2
WP_CLI_VERSION=2.12.0
sudo() {
    printf '<%s>' "$@" >> "$TRACE"
    printf '\\n' >> "$TRACE"
    case "$*" in
        mktemp*) printf /fixture/candidate ;;
        'install -m '*) [ "$FAIL_AT" != copy ] || return 37 ;;
        *' node-toolchain install') [ "$FAIL_AT" != node ] || return 41 ;;
        *' python-toolchain install') [ "$FAIL_AT" != python ] || return 43 ;;
        'mv -f '*) [ "$FAIL_AT" != publish ] || return 47 ;;
    esac
    return 0
}
prepare_upgrade_snapshot() { :; }
install_composer() { :; }
install_wp_cli() { :; }
verify_scheduler_installer_admission() { :; }
prepare_node_toolchain_snapshot() { :; }
fluxo_message() { :; }
'''+body+'install_fluxo_binary\nprintf CONTINUED\n'
                result=subprocess.run(['bash','-c',script],env={**os.environ,'TRACE':str(trace),'FAIL_AT':failure},capture_output=True,text=True,timeout=2)
                results.append((result.returncode,result.stdout,result.stderr,trace.read_text()))
            self.assertEqual(results[0],results[1],failure)
            self.assertEqual(results[1][0],dict(none=0,copy=37,node=41,python=43,publish=47)[failure])
            self.assertEqual('CONTINUED' in results[1][1],failure=='none')

    def test_cron_install_rechecks_for_new_jobs_under_apt_lock(self):
        source=(ROOT/'install.sh').read_text()
        guard=source.split("""/guard.py" >/dev/null <<'PY'\n""",1)[1].split("\nPY\n",1)[0]
        initial={'action':'install-cron','packages':{},'allowed_new':['cron','cron-daemon-common']}
        (self.path/'scheduler.json').write_text(json.dumps(initial))
        candidate=str(self.path/'candidate')
        (self.path/'policy-candidate').write_text(candidate+'\n')
        for action,packages in [('install-cron',{}),('blocked',{}),('preserve',{'cron':'1'}),('install-cron',{'cron-daemon-common':'1'})]:
            with self.subTest(action=action,packages=packages):
                def output(command,**kwargs):
                    if command[0]=='/usr/bin/dpkg-query':
                        return ''
                    self.assertEqual(command,[candidate,'scheduler-installer-policy','fresh'])
                    self.assertEqual(kwargs['stdin'],subprocess.DEVNULL)
                    return json.dumps(dict(action=action,packages=packages))
                code=compile(guard,'installer-apt-guard','exec')
                with mock.patch('subprocess.check_output',side_effect=output), mock.patch.object(sys,'stdin',[]), mock.patch.object(sys,'argv',['guard.py']):
                    if action=='install-cron' and not packages:
                        exec(code,{'__file__':str(self.path/'guard.py')})
                    else:
                        with self.assertRaisesRegex(SystemExit,'Scheduling configuration changed'):
                            exec(code,{'__file__':str(self.path/'guard.py')})

    def test_host_checks_report_only_the_observed_blocker(self):
        source=(ROOT/'install.sh').read_text()
        def function(name):
            return name+'() {'+source.split(name+'() {',1)[1].split('\n}\n',1)[0]+'\n}\n'
        body='set -Eeuo pipefail\n'+HELPERS+''.join(function(name) for name in (
            'detect_arch','validate_host_platform','validate_existing_fluxo_account',
            'validate_management_cidr','firewall_ssh_ports','read_port_listeners','ensure_dashboard_ports_free',
            'preflight_host','load_installer_preferences','prepare_fluxo_binary'))
        # Exercise the real kernel bind check without relying on the test
        # machine's use of Fluxo's production port.
        busy=socket.socket()
        self.addCleanup(busy.close)
        busy.bind(("127.0.0.1",0))
        busy.listen()
        body=body.replace('probe.bind(("127.0.0.1", 6060))',
                          f'probe.bind(("127.0.0.1", {busy.getsockname()[1]}))')
        release=self.path/'os-release'
        body=body.replace('/etc/os-release',shlex.quote(str(release))).replace('/run/systemd/system','"$SYSTEMD_DIR"')
        body+=r'''
scenario=$1
SYSTEMD_DIR=/; EXISTING_INSTALL=false; MANAGED_FLUXO_ACCOUNT=false
DASHBOARD_PORT=9595; INSTALL_NODE=false; INSTALL_MYSQL=false; INSTALL_REDIS=false
INSTALL_POSTGRES=false; INSTALL_PYTHON=false; MYSQL_EXISTS=false; POSTGRES_EXISTS=false
REDIS_EXISTS=false; UFW_WAS_ACTIVE=false; HARDEN_SSH=false; SSH_HARDENING_EXPLICIT=false
MANAGEMENT_CIDR=""; SSH_PORTS=""
case "$scenario" in
 systemd_unavailable) SYSTEMD_DIR=/dev/null/absent ;;
 terminal_required) INSTALL_NODE="" ;;
 ssh_key_required) HARDEN_SSH=true; SSH_HARDENING_EXPLICIT=true ;;
 invalid_management_cidr) MANAGEMENT_CIDR=invalid ;;
 firewall_conflict) MANAGEMENT_CIDR=192.0.2.1/32 ;;
esac
fluxo_message() { echo "$2"; }
command() {
    if [ "$1" = -v ]; then
        case "$2" in
            node|redis-server) return 1 ;;
            sshd) [ "$scenario" != ssh_server_missing ]; return ;;
            ss) [ "$scenario" != missing_command ]; return ;;
            *) return 0 ;;
        esac
    fi
    builtin command "$@"
}
uname() { if [ "$scenario" = unsupported_arch ]; then echo riscv64; else echo x86_64; fi; }
id() { [ "$scenario" = account_conflict ]; }
validate_existing_fluxo_installation() { :; }
detect_existing_dashboard_runtime() { :; }
recover_runtime_before_upgrade() { :; }
local_database_server_exists() { return 1; }
sleep() { :; }
installer_preferences() { [ "$scenario" != preferences_failed ] || return 1; echo '- - - - -'; }
ensure_openssh_runtime_directory() { [ "$scenario" != ssh_runtime_failed ]; }
sudo() {
    case "$*" in
        -v) [ "$scenario" != sudo_failed ] ;;
        'test -e /run/sshd') return 0 ;;
        'test -s /root/.ssh/authorized_keys') return 1 ;;
        'ss '*)
            echo 'sudo: unable to resolve host PRIVATE_HOST' >&2
            case "$scenario:$*" in
                port_check_failed:*) echo PRIVATE_SS_ERROR; return 1 ;;
                dashboard_port_busy:*:9595|diagnostic_port_busy:*:6060|both_ports_busy:*) echo PRIVATE_LISTENER ;;
            esac ;;
        'systemctl show ssh.socket '*)
            case "$scenario" in
                custom_socket) printf 'Listen=0.0.0.0:2022 (Stream) [::]:2022 (Stream)\nListen=[::]:2220 (Stream)\nLoadState=loaded\nActiveState=active\n' ;;
                unknown_socket) printf 'Listen=/run/unknown (Stream)\nLoadState=loaded\nActiveState=active\n' ;;
                missing_socket) printf 'LoadState=not-found\nActiveState=inactive\n' ;;
                *) printf 'LoadState=loaded\nActiveState=inactive\n' ;;
            esac ;;
        'sshd -T '*)
            case "$scenario" in
                ssh_config_failed) echo PRIVATE_SSH_ERROR; return 1 ;;
                ssh_port_unknown) echo 'port 70000' ;;
                no_port) echo 'addressfamily any' ;;
                *) printf 'port 22\nport 2222\n' ;;
            esac ;;
        'env LC_ALL=C LANGUAGE=C ufw status')
            echo 'sudo: unable to resolve host PRIVATE_HOST' >&2
            case "$scenario" in
                firewall_check_failed) echo PRIVATE_FIREWALL_ERROR; return 1 ;;
                firewall_conflict|firewall_inconsistent|active) echo 'Status: active' ;;
                unexpected) echo 'Unexpected' ;;
                *) echo 'Status: inactive' ;;
            esac ;;
        'grep '*) [[ "$scenario" = active || "$scenario" = firewall_conflict ]] ;;
        *) echo "Unexpected command" >&2; exit 88 ;;
    esac
}
installer_report_open
trap 'installer_report_freeze; echo "report=$INSTALLER_REPORT_STAGE/$INSTALLER_REPORT_STEP/$INSTALLER_REPORT_CAUSE/$INSTALLER_REPORT_TOOL_EXIT/$INSTALLER_REPORT_HTTP_STATUS"' EXIT
# On fresh hosts the platform gate must run before artifact selection.
case "$scenario" in
    unsupported_os|old_ubuntu|interim|mismatch|unsupported_arch|os_unreadable|systemd_unavailable)
        INSTALLER_REPORT_ORIGIN=fresh
        mktemp() { return 87; }
        prepare_fluxo_binary
        exit 88 ;;
esac
preflight_host
if [ "$scenario" = custom_socket ]; then
    [[ "$SSH_PORTS" = $'2022\n2220' ]]
else
    [[ "$SSH_PORTS" = $'22\n2222' ]]
fi
if [ "$scenario" = active ]; then [ "$UFW_WAS_ACTIVE" = true ]; fi
'''
        cases={
            'dashboard_port_busy':'Dashboard port 9595','diagnostic_port_busy':'Diagnostic port 6060',
            'both_ports_busy':'9595 and diagnostic port 6060','port_check_failed':'Unable to inspect',
            'unsupported_os':'debian','old_ubuntu':'20.04','os_unreadable':'Unable to identify',
            'unsupported_arch':'riscv64','systemd_unavailable':'systemd','missing_command':"'ss'",
            'sudo_failed':'administrator access','account_conflict':'already exists',
            'invalid_management_cidr':'IPv4','preferences_failed':'','terminal_required':'no terminal',
            'ssh_server_missing':'OpenSSH server (sshd)','ssh_runtime_failed':'',
            'ssh_config_failed':'sudo sshd -t','ssh_port_unknown':'invalid port','no_port':'No SSH port',
            'ssh_key_required':'valid root authorized key','firewall_check_failed':'UFW',
            'firewall_inconsistent':'reports active','firewall_conflict':'--management-cidr',
            'unexpected':'unrecognized','active':'','clean':'',
            'interim':'25.10','mismatch':'24.04','custom_socket':'','missing_socket':'',
            'unknown_socket':'SSH listening ports',
        }
        for scenario,message in cases.items():
            with self.subTest(scenario=scenario):
                release.write_text({'unsupported_os':'ID=debian\n','old_ubuntu':'ID=ubuntu\nVERSION_ID=20.04\n',
                    'interim':'ID=ubuntu\nVERSION_ID=25.10\nVERSION_CODENAME=questing\n',
                    'mismatch':'ID=ubuntu\nVERSION_ID=24.04\nVERSION_CODENAME=jammy\n',
                    'os_unreadable':'ID=ubuntu\n'}.get(scenario,'ID=ubuntu\nVERSION_ID=22.04\nVERSION_CODENAME=jammy\n'))
                result=subprocess.run(['bash','-c',body,'preflight',scenario],start_new_session=True,
                    capture_output=True,text=True,timeout=8)
                passed=scenario in ('clean','active','custom_socket','missing_socket')
                self.assertEqual(result.returncode,0 if passed else 1,result.stdout+result.stderr)
                self.assertIn(message,result.stdout)
                cause={'old_ubuntu':'unsupported_os','no_port':'ssh_port_unknown',
                    'interim':'unsupported_os','mismatch':'unsupported_os','unknown_socket':'ssh_port_unknown',
                    'unexpected':'firewall_check_failed'}.get(scenario,scenario)
                self.assertEqual(result.stdout.splitlines()[-1],
                    'report=preflight/host_preflight/'+('unknown' if passed else cause)+'//')
                if not passed:
                    args=['fresh','fresh','failed','','v0.4.72','','preflight','installer_failed','1']
                    payload=m.report(args+['host_preflight',cause,'',''],self.identity())
                    self.assertNotIn('PRIVATE_',json.dumps(payload))
                    self.assertEqual(payload['diagnostic']['cause'],cause)
                    handoff='preflight|installer_failed|host_preflight|'+cause+'||'
                    panel=m.panel_result(BASE+['unknown','unknown','',''],handoff,self.identity())
                    self.assertEqual(payload['diagnostic'],panel['diagnostic'])

    def test_enum_contract_matches_shell_and_python_and_body_stays_bounded(self):
        context='INSTALLER_REPORT_PID="$BASHPID"\nINSTALLER_REPORT_ACTIVE=true\nFLUXO_REPO=FabioTECH1/fluxo\nINSTALLER_REPORT_ORIGIN=existing\nREINSTALL=false\n'
        for step in m.DIAGNOSTIC_STEPS:
            value=self.shell(context+'INSTALLER_REPORT_STEP='+step+'\n',1)
            self.assertEqual(value.splitlines()[-4],step)
        for cause in m.DIAGNOSTIC_CAUSES:
            value=self.shell(context+'INSTALLER_REPORT_CAUSE='+cause+'\n',1)
            self.assertEqual(value.splitlines()[-3],cause)
        for step in m.DIAGNOSTIC_STEPS:
            for cause in m.DIAGNOSTIC_CAUSES:
                value=m.report(BASE+[step,cause,'255','599'],self.identity())
                self.assertEqual(set(value['diagnostic']),{'step','cause','tool_exit_code','http_status'})
                self.assertLessEqual(len(json.dumps(value).encode('ascii')),2048)

    def test_download_url_is_not_in_child_argv_or_output_and_config_is_one_value(self):
        text=(ROOT/'install.sh').read_text();body=HELPERS+'curl_fetch() {'+text.split('curl_fetch() {',1)[1].split('\n}\n',1)[0]+'\n}\n'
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
        text=(ROOT/'install.sh').read_text();body=HELPERS+'curl_fetch() {'+text.split('curl_fetch() {',1)[1].split('\n}\n',1)[0]+'\n}\n'
        destination=self.path/'artifact'
        # A local curlrc must not re-enable tracing of a signed URL.
        curl_home=self.path/'curl-home';curl_home.mkdir();trace=self.path/'private-trace'
        (curl_home/'.curlrc').write_text('verbose\ntrace-ascii = '+str(trace)+'\n')
        result=subprocess.run(['bash','-c',body+'curl_fetch "$1" "$2" 5','fixture',str(destination),f'http://127.0.0.1:{server.server_port}/start'],env={**os.environ,'CURL_HOME':str(curl_home)},capture_output=True,text=True,timeout=8)
        self.assertEqual(result.returncode,0,result.stderr);self.assertEqual(destination.read_bytes(),b'verified-by-caller');self.assertNotIn('PRIVATE',result.stdout+result.stderr);self.assertFalse(trace.exists())

if __name__=='__main__':unittest.main()
