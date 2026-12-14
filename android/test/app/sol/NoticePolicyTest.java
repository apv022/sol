package app.sol;

public class NoticePolicyTest {
    public static void main(String[] args) {
        if (NoticePolicy.allowed(false, false, 0, 10) || NoticePolicy.allowed(true, true, 11, 10)
                || !NoticePolicy.allowed(true, false, 11, 10)
                || !NoticePolicy.chat(false, "raygent", "", "sender", "host-123")
                || NoticePolicy.chat(false, "raygent", "contact", "sender", "host-123")
                || NoticePolicy.chat(true, "raygent", "", "sender", "host-123")
                || NoticePolicy.chat(false, "raygent", "", "sender", "../x")) throw new AssertionError();
        System.out.println("NoticePolicy: 7 checks passed");
    }
}
