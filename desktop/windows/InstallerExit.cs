namespace Cage.Windows;

internal static class InstallerExit
{
    // packaging/windows/installer-exit-codes.nsh is the only copy of this number.
    internal static readonly int RegistrationIncomplete = Read("CAGE_EXIT_REGISTRATION_INCOMPLETE");

    internal static bool PublishedWithIncompleteRegistration(int exitCode) => exitCode == RegistrationIncomplete;

    private static int Read(string name)
    {
        using var resource = typeof(InstallerExit).Assembly.GetManifestResourceStream("Cage.InstallerExitCodes.nsh")
            ?? throw new InvalidOperationException("缺少安装退出码定义");
        using var reader = new StreamReader(resource);
        var prefix = "!define " + name + " ";
        while (reader.ReadLine() is { } line)
        {
            var trimmed = line.Trim();
            if (!trimmed.StartsWith(prefix, StringComparison.Ordinal)) continue;
            if (int.TryParse(trimmed[prefix.Length..].Trim(), out var value) && value is > 0 and not 2)
                return value;
            break;
        }
        throw new InvalidOperationException("安装退出码定义无效");
    }
}
