"""Use Android's own confirmation UI on the disposable English AOSP image."""
import re
import subprocess
import sys
import time
import xml.etree.ElementTree as ET

settings = sys.argv[1] == 'settings'
label = sys.argv[2] if len(sys.argv) > 2 else 'Sol'  # the app the screen must be about
for attempt in range(15):
    time.sleep(2)
    subprocess.run(['adb','shell','uiautomator','dump','/sdcard/window.xml'], check=True)
    xml = subprocess.check_output(['adb','exec-out','cat','/sdcard/window.xml'])
    root = ET.fromstring(xml)
    texts = [n.get('text','') for n in root.iter('node')]
    print(texts)
    if not any(label in text for text in texts):
        continue
    for node in root.iter('node'):
        package = node.get('package')
        if sys.argv[1] == 'pin':
            # "Add to Home screen" is the title and is enabled but never places a pin.
            if (package != 'com.android.launcher3' or node.get('clickable') != 'true'
                    or node.get('text','').lower() != 'add automatically'):
                continue
        elif sys.argv[1] == 'audio':
            if package != 'com.android.permissioncontroller' or not node.get('resource-id','').endswith(':id/permission_allow_foreground_only_button'):
                continue
        elif settings:
            if package != 'com.android.settings' or node.get('class') != 'android.widget.Switch' or node.get('checked') != 'false':
                continue
        elif sys.argv[1] == 'public':
            if package not in ('com.android.packageinstaller', 'com.google.android.packageinstaller') or node.get('text','').lower() not in ('update','install'):
                continue
        elif package != 'com.android.packageinstaller' or node.get('text','').lower() not in ('update','install'):
            continue
        if node.get('enabled') != 'true':
            continue
        x,y,r,b = map(int,re.findall(r'\d+',node.get('bounds')))
        subprocess.run(['adb','shell','input','tap',str((x+r)//2),str((y+b)//2)], check=True)
        time.sleep(2)
        sys.exit(0)
sys.exit("Expected " + label + " confirmation missing")
